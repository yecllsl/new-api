package openai

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

// extractOpenAIStreamError inspects a raw SSE JSON payload for a top-level
// non-empty error object or non-empty error string (such as LiteLLM's mid-stream
// data: {"error": {...}}). Scalar false/true/0, null, arrays, and empty objects
// {} are explicitly ignored so benign fields like "error": false never abort a stream.
func extractOpenAIStreamError(data string) (code, errType string, status int, isErr bool) {
	errVal := ojson.Get(data, "error")
	if !errVal.Exists() {
		return "", "", 0, false
	}
	if errVal.IsObject() {
		hasNonEmptyField := false
		errVal.ForEach(func(_, v ojson.Result) bool {
			if v.Type == ojson.Null {
				return true
			}
			if v.Type == ojson.String && strings.TrimSpace(v.Str) == "" {
				return true
			}
			hasNonEmptyField = true
			return false
		})
		if !hasNonEmptyField {
			return "", "", 0, false
		}
		errType = strings.TrimSpace(errVal.Get("type").String())
		if codeVal := errVal.Get("code"); codeVal.Exists() && codeVal.Type != ojson.Null {
			code = strings.TrimSpace(codeVal.String())
		}
		if code == "" {
			code = errType
		}
		if errType == "" && code == "" {
			errType = "upstream_error"
		}
		if statusVal := errVal.Get("status"); statusVal.Exists() && statusVal.Int() > 0 {
			status = int(statusVal.Int())
		}
		if status == 0 {
			if codeInt := errVal.Get("code").Int(); codeInt >= 400 && codeInt <= 599 {
				status = int(codeInt)
			}
		}
		return code, errType, status, true
	}
	if errVal.Type == ojson.String && strings.TrimSpace(errVal.Str) != "" {
		return "upstream_error", "upstream_error", 0, true
	}
	return "", "", 0, false
}

// forwardOpenAIStreamError delivers an upstream SSE error frame verbatim
// without running forceFormat or thinkToContent deserialization (which would
// strip the top-level "error" field into an empty chunk).
func forwardOpenAIStreamError(c *gin.Context, info *relaycommon.RelayInfo, data string) error {
	if info.RelayFormat == types.RelayFormatClaude {
		info.SendResponseCount++
		errVal := ojson.Get(data, "error")
		errType := strings.TrimSpace(errVal.Get("type").String())
		if errType == "" {
			errType = "api_error"
		}
		errMsg := strings.TrimSpace(errVal.Get("message").String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(errVal.String())
		}
		return helper.ClaudeData(c, dto.ClaudeResponse{
			Type: "error",
			Error: types.ClaudeError{
				Type:    errType,
				Message: errMsg,
			},
		})
	}
	info.SendResponseCount++
	return helper.StringData(c, data)
}

// 辅助函数
func HandleStreamFormat(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool) error {
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		info.SendResponseCount++
		return sendStreamData(c, info, data, forceFormat, thinkToContent)
	case types.RelayFormatClaude:
		return handleClaudeFormat(c, data, info, nil)
	case types.RelayFormatGemini:
		// The stateful relaykit path owns its chunk counter so multi-hop and
		// direct conversions observe the same stream state semantics.
		return handleGeminiFormat(c, data, info)
	}
	return nil
}

func handleClaudeFormat(c *gin.Context, data string, info *relaycommon.RelayInfo, finalUsage *dto.Usage) error {
	state := info.EnsureClaudeConvertInfo()
	if state.Done {
		return nil
	}
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(data), &streamResponse); err != nil {
		return err
	}

	// The Chat DTO has no error field. An upstream error must not turn
	// into a successful usage-only chunk when the host supplies finalUsage.
	if info.StreamStatus.ResponseFailed() && (len(streamResponse.Choices) == 0 || streamResponse.IsFinished()) {
		state.Done = true
		helper.StreamErrorData(c, info.RelayFormat, types.NewError(fmt.Errorf("upstream chat stream failed"), types.ErrorCodeBadResponse))
		return nil
	}
	// Preserve provider-specific normalization (for example cache hits)
	// on a real usage frame. Never turn an estimate into an upstream event.
	if finalUsage != nil && streamResponse.Usage != nil {
		streamResponse.Usage = dto.MergeUsageNonZero(streamResponse.Usage, finalUsage)
	}
	// Count each decoded chunk here, including the buffered final chunk.
	// The converter owns the message lifecycle independently of this count.
	info.IncrSendResponseCount()
	result, err := service.ConvertStreamResponse(c, info, types.RelayFormatClaude, &streamResponse)
	if err != nil {
		return err
	}
	claudeResponses, ok := result.Value.([]*dto.ClaudeResponse)
	if !ok {
		return fmt.Errorf("expected Claude stream responses, got %T", result.Value)
	}
	// The converter waits for trailing usage after a finish. If no finish
	// arrived, only a clean [DONE] can confirm completion.
	if finalUsage != nil && !state.Done {
		end := info.StreamStatus.OutcomeSnapshot()
		if end.Response == relaycommon.ResponseOutcomeCompleted ||
			(end.Response == relaycommon.ResponseOutcomeUnknown && end.EndReason == relaycommon.StreamEndReasonDone && !end.HasErrors) {
			// Fill gaps with the host estimate without modifying the billing snapshot.
			fallback := dto.MergeUsageNonZero(nil, finalUsage)
			state.Usage = dto.MergeUsageNonZero(fallback, state.Usage)
			claudeResponses = append(claudeResponses, relayconvert.FinalizeStreamResponseOpenAI2Claude(info)...)
		}
	}
	for _, resp := range claudeResponses {
		if resp.Type == "error" {
			info.StreamStatus.MarkFailed(string(types.ErrorCodeBadResponse), "api_error", 0)
		}
		helper.ClaudeData(c, *resp)
	}
	return nil
}

func handleGeminiFormat(c *gin.Context, data string, info *relaycommon.RelayInfo) error {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(data), &streamResponse); err != nil {
		logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
		return err
	}

	state, err := chatToGeminiStreamState(info, &streamResponse)
	if err != nil {
		return err
	}
	results, err := service.ConvertStreamResponseChunk(c, info, state, &streamResponse)
	if err != nil {
		return err
	}
	return sendGeminiStreamResults(c, results)
}

func chatToGeminiStreamState(info *relaycommon.RelayInfo, streamResponse *dto.ChatCompletionsStreamResponse) (*relayconvert.ResponseStreamState, error) {
	if info != nil && info.ChatToGeminiStreamState != nil {
		state, ok := info.ChatToGeminiStreamState.(*relayconvert.ResponseStreamState)
		if !ok || state == nil {
			return nil, fmt.Errorf("invalid Chat-to-Gemini stream state %T", info.ChatToGeminiStreamState)
		}
		return state, nil
	}

	state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAI, types.RelayFormatGemini, relayconvert.ResponseStreamOptions{
		ID:      streamResponse.Id,
		Model:   streamResponse.Model,
		Created: streamResponse.Created,
	})
	if err != nil {
		return nil, err
	}
	if info != nil {
		info.ChatToGeminiStreamState = state
	}
	return state, nil
}

func sendGeminiStreamResults(c *gin.Context, results []relayconvert.ResponseResult) error {
	for _, result := range results {
		geminiResponse, ok := result.Value.(*dto.GeminiChatResponse)
		if !ok {
			return fmt.Errorf("expected Gemini stream response, got %T", result.Value)
		}
		if geminiResponse == nil {
			continue
		}
		data, err := common.Marshal(geminiResponse)
		if err != nil {
			logger.LogError(c, common.LogText("failed to marshal gemini response: %s", err.Error()))
			return err
		}
		c.Render(-1, common.CustomEvent{Data: "data: " + string(data)})
		_ = helper.FlushWriter(c)
	}
	return nil
}

func ProcessStreamResponse(streamResponse dto.ChatCompletionsStreamResponse, responseTextBuilder *strings.Builder, toolCount *int) error {
	for _, choice := range streamResponse.Choices {
		responseTextBuilder.WriteString(choice.Delta.GetContentString())
		responseTextBuilder.WriteString(choice.Delta.GetReasoningContent())
		if choice.Delta.ToolCalls != nil {
			if len(choice.Delta.ToolCalls) > *toolCount {
				*toolCount = len(choice.Delta.ToolCalls)
			}
			for _, tool := range choice.Delta.ToolCalls {
				responseTextBuilder.WriteString(tool.Function.Name)
				responseTextBuilder.WriteString(tool.Function.Arguments)
			}
		}
	}
	return nil
}

func processTokenData(info *relaycommon.RelayInfo, data string, responseTextBuilder *strings.Builder, toolCount *int) error {
	switch info.RelayMode {
	case relayconstant.RelayModeChatCompletions:
		var streamResponse dto.ChatCompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			return err
		}
		info.ObserveResponseModel(streamResponse.Model)
		return ProcessStreamResponse(streamResponse, responseTextBuilder, toolCount)
	case relayconstant.RelayModeCompletions:
		var streamResponse dto.CompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			return err
		}
		processCompletionsStreamResponse(streamResponse, responseTextBuilder)
	}
	return nil
}

func processCompletionsStreamResponse(streamResponse dto.CompletionsStreamResponse, responseTextBuilder *strings.Builder) {
	for _, choice := range streamResponse.Choices {
		responseTextBuilder.WriteString(choice.Text)
	}
}

func handleLastResponse(lastStreamData string, responseId *string, createAt *int64,
	systemFingerprint *string, model *string, usage **dto.Usage,
	containStreamUsage *bool, info *relaycommon.RelayInfo,
	shouldSendLastResp *bool) error {

	var lastStreamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(lastStreamData), &lastStreamResponse); err != nil {
		return err
	}

	*responseId = lastStreamResponse.Id
	*createAt = lastStreamResponse.Created
	*systemFingerprint = lastStreamResponse.GetSystemFingerprint()
	*model = lastStreamResponse.Model

	if service.ValidUsage(lastStreamResponse.Usage) {
		*containStreamUsage = true
		*usage = dto.MergeUsageNonZero(*usage, lastStreamResponse.Usage)
		if !info.ShouldIncludeUsage {
			*shouldSendLastResp = lo.SomeBy(lastStreamResponse.Choices, func(choice dto.ChatCompletionsStreamResponseChoice) bool {
				return choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != ""
			})
		}
	}

	return nil
}

func HandleFinalResponse(c *gin.Context, info *relaycommon.RelayInfo, lastStreamData string,
	responseId string, createAt int64, model string, systemFingerprint string,
	usage *dto.Usage, containStreamUsage bool) {

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if info.ShouldIncludeUsage && !containStreamUsage {
			response := helper.GenerateFinalUsageResponse(responseId, createAt, model, *usage)
			response.SetSystemFingerprint(systemFingerprint)
			helper.ObjectData(c, response)
		}
		helper.Done(c)

	case types.RelayFormatClaude:
		if lastStreamData == "" {
			return
		}
		if err := handleClaudeFormat(c, lastStreamData, info, usage); err != nil {
			common.SysLog(common.LogText("error converting Claude stream response: %s", err.Error()))
		}

	case types.RelayFormatGemini:
		var streamResponse dto.ChatCompletionsStreamResponse
		if err := common.Unmarshal(common.StringToByteSlice(lastStreamData), &streamResponse); err != nil {
			common.SysLog(common.LogText("error unmarshalling stream response: %s", err.Error()))
			return
		}

		state, err := chatToGeminiStreamState(info, &streamResponse)
		if err != nil {
			common.SysLog(common.LogText("error creating Gemini stream state: %s", err.Error()))
			return
		}
		state.SetUsage(usage)

		results, err := service.ConvertStreamResponseChunk(c, info, state, &streamResponse)
		if err != nil {
			common.SysLog(common.LogText("error converting final Gemini stream response: %s", err.Error()))
			return
		}
		if err := sendGeminiStreamResults(c, results); err != nil {
			common.SysLog(common.LogText("error sending final Gemini stream response: %s", err.Error()))
			return
		}

		results, err = service.FinalizeStreamResponse(c, info, state)
		if err != nil {
			common.SysLog(common.LogText("error finalizing Gemini stream response: %s", err.Error()))
			return
		}
		if err := sendGeminiStreamResults(c, results); err != nil {
			common.SysLog(common.LogText("error sending finalized Gemini stream response: %s", err.Error()))
		}
	}
}
