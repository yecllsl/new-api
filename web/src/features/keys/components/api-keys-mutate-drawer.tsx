/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, KeyRound, Settings2, WalletCards } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useForm, type SubmitErrorHandler } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  sideDrawerSwitchItemClassName,
  sideWorkbenchContentClassName,
  sideWorkbenchFooterClassName,
  sideWorkbenchFormClassName,
  sideWorkbenchHeaderClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { RelatedPolicyLink } from '@/features/system-settings/request-policies/related-policy-link'
import { useStatus } from '@/hooks/use-status'
import { getUserModels, getUserGroups } from '@/lib/api'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import {
  requireServerSuccess,
  translateServerText,
} from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  createApiKey,
  updateApiKey,
  getApiKey,
  getTokenAutoGroups,
  getKeySelectionCapabilities,
  postKeySelectionRatePreview,
} from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import {
  getApiKeyFormSchema,
  type ApiKeyFormValues,
  getApiKeyFormDefaultValues,
  transformFormDataToPayload,
  transformApiKeyToFormDefaults,
} from '../lib'
import {
  buildSelectionScopePayload,
  generateAutoKeyName,
  hydrateSelectionState,
  isDirectCapabilityGroup,
  isValidDisplayTier,
  matchQuickPreset,
  pickSampleModel,
  QUICK_PRESET_OPTIONS,
  type QuickCardId,
  type QuickPresetOption,
} from '../lib/key-selection'
import type {
  ApiKey,
  KeySelectionCapabilities,
  KeySelectionFamily,
  KeySelectionModality,
  RatePreviewRequest,
} from '../types'
import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from './api-key-group-combobox'
import { useApiKeys } from './api-keys-provider'
import { AutoGroupOrderEditor } from './auto-group-order-editor'
import {
  KeySelectionWorkbench,
  type WorkbenchSelectionState,
} from './key-selection-workbench'

type ApiKeyMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: ApiKey
}

function createInitialWorkbenchSelection(
  capabilities?: KeySelectionCapabilities
): WorkbenchSelectionState {
  return {
    activeCardId: null,
    activeOptionId: null,
    modality: 'all',
    family: 'all',
    displayTier: '',
    maxRate: '',
    qualityGate: false,
    sampleModel: pickSampleModel({
      modality: 'all',
      family: 'all',
      sampleModelsMap: capabilities?.sample_models,
    }),
    priceMode: false,
    lockedLlmHint: '',
  }
}

export function ApiKeysMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: ApiKeyMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  const currentRowId = currentRow?.id
  const { triggerRefresh } = useApiKeys()
  const { status, loading: statusLoading } = useStatus()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [initializedTarget, setInitializedTarget] = useState<string | null>(
    null
  )
  const [selection, setSelection] = useState<WorkbenchSelectionState>(() =>
    createInitialWorkbenchSelection()
  )
  const defaultUseAutoGroup = status?.default_use_auto_group === true

  // Probe BFF key-selection capabilities; gracefully fall back to native form on failure/404.
  const { data: capabilities, isPending: capabilitiesPending } = useQuery({
    queryKey: ['key-selection-capabilities'],
    queryFn: getKeySelectionCapabilities,
    enabled: open,
    retry: false,
    meta: { errorToast: false },
  })
  const workbenchEnabled = Boolean(capabilities?.groups?.length)

  // Fetch models
  const { data: modelsData } = useQuery({
    queryKey: ['user-models'],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: open,
    staleTime: 0,
  })

  // Fetch groups
  const {
    data: groupsData,
    isFetched: groupsFetched,
    isFetching: groupsFetching,
  } = useQuery({
    queryKey: ['user-groups'],
    queryFn: async () => requireServerSuccess(await getUserGroups()),
    enabled: open,
    staleTime: 0,
  })

  const {
    data: apiKeyData,
    isFetched: apiKeyFetched,
    isFetching: apiKeyFetching,
  } = useQuery({
    queryKey: ['api-key', currentRowId],
    queryFn: async () =>
      requireServerSuccess(await getApiKey(currentRowId ?? 0)),
    enabled: open && isUpdate && currentRowId !== undefined,
    staleTime: 0,
  })

  const {
    data: autoGroupsData,
    isFetched: autoGroupsFetched,
    isFetching: autoGroupsFetching,
  } = useQuery({
    queryKey: ['token-auto-groups'],
    queryFn: async () => requireServerSuccess(await getTokenAutoGroups()),
    enabled: open,
    staleTime: 0,
  })

  const models = modelsData?.data || []
  const groups = useMemo<ApiKeyGroupOption[]>(
    () =>
      Object.entries(groupsData?.data || {}).map(([key, info]) => ({
        value: key,
        label: key,
        desc: info.desc ? translateServerText(t, info.desc) : key,
        ratio: info.ratio,
      })),
    [groupsData, t]
  )
  const backendHasAuto = groups.some((g) => g.value === 'auto')
  const availableAutoGroupNames = useMemo(
    () => groups.filter((group) => group.value !== 'auto').map((g) => g.value),
    [groups]
  )
  const globalAutoGroups = useMemo(() => {
    const available = new Set(availableAutoGroupNames)
    return (autoGroupsData?.data?.groups || []).filter((group) =>
      available.has(group)
    )
  }, [autoGroupsData, availableAutoGroupNames])
  const globalAutoGroupOptions = useMemo(() => {
    const groupsByValue = new Map(groups.map((group) => [group.value, group]))
    return globalAutoGroups.flatMap((group) => {
      const option = groupsByValue.get(group)
      return option ? [option] : []
    })
  }, [globalAutoGroups, groups])
  const maxAutoGroups =
    Number.isInteger(autoGroupsData?.data?.max_count) &&
    Number(autoGroupsData?.data?.max_count) > 0
      ? Number(autoGroupsData?.data?.max_count)
      : 5
  const schema = useMemo(
    () => getApiKeyFormSchema(t, maxAutoGroups, workbenchEnabled),
    [t, maxAutoGroups, workbenchEnabled]
  )

  const form = useForm<ApiKeyFormValues>({
    resolver: zodResolver(schema),
    defaultValues: getApiKeyFormDefaultValues(defaultUseAutoGroup),
  })

  // Load existing data when updating or initializing create mode
  useEffect(() => {
    if (!open) {
      form.reset(
        getApiKeyFormDefaultValues(defaultUseAutoGroup && backendHasAuto)
      )
      setSelection(createInitialWorkbenchSelection())
      setInitializedTarget(null)
      return
    }
    if (capabilitiesPending) return

    if (workbenchEnabled && capabilities) {
      if (isUpdate && (!apiKeyFetched || apiKeyFetching)) return
      if (!isUpdate && statusLoading) return

      const target =
        isUpdate && currentRow ? `wb-update:${currentRow.id}` : 'wb-create'
      if (initializedTarget === target) return

      if (isUpdate && currentRow) {
        if (apiKeyData?.success && apiKeyData.data) {
          const hydrated = hydrateSelectionState({
            group: apiKeyData.data.group ?? '',
            selectionScope: apiKeyData.data.selection_scope,
            capabilities,
          })
          const defaults = transformApiKeyToFormDefaults(
            apiKeyData.data,
            availableAutoGroupNames,
            maxAutoGroups
          )
          form.reset({
            ...defaults,
            group: hydrated.group,
          })
          const matched = matchQuickPreset({
            group: hydrated.group,
            qualityGate: hydrated.qualityGate,
            modality: hydrated.modality,
            family: hydrated.family,
            displayTier: hydrated.displayTier,
            maxRate: hydrated.maxRate,
            customModelsCount: defaults.model_limits.length,
          })
          setSelection({
            activeCardId: matched?.cardId ?? null,
            activeOptionId: matched?.id ?? null,
            modality: hydrated.modality,
            family: hydrated.family,
            displayTier: hydrated.displayTier,
            maxRate: hydrated.maxRate,
            qualityGate: hydrated.qualityGate,
            sampleModel: pickSampleModel({
              modality: hydrated.modality,
              family: hydrated.family,
              customModels: defaults.model_limits,
              sampleModelsMap: capabilities.sample_models,
            }),
            priceMode: false,
            lockedLlmHint: '',
          })
          if (defaults.model_limits.length > 0 || defaults.allow_ips) {
            setAdvancedOpen(true)
          }
          setInitializedTarget(target)
        }
      } else {
        const defaultGroup =
          capabilities.groups.find(
            (g) => g.id === 'route-cost' && g.status === 'open'
          )?.id ??
          capabilities.groups.find((g) => g.status === 'open')?.id ??
          'route-cost'
        form.reset({
          ...getApiKeyFormDefaultValues(false),
          group: defaultGroup,
          cross_group_retry: false,
        })
        setSelection(createInitialWorkbenchSelection(capabilities))
        setInitializedTarget(target)
      }
      return
    }

    if (
      !groupsFetched ||
      groupsFetching ||
      !autoGroupsFetched ||
      autoGroupsFetching
    ) {
      return
    }
    if (isUpdate && (!apiKeyFetched || apiKeyFetching)) return
    if (!isUpdate && statusLoading) return

    const target = isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
    if (initializedTarget === target) return
    if (isUpdate && currentRow) {
      if (apiKeyData?.success && apiKeyData.data) {
        form.reset(
          transformApiKeyToFormDefaults(
            apiKeyData.data,
            availableAutoGroupNames,
            maxAutoGroups
          )
        )
        setInitializedTarget(target)
      }
    } else {
      form.reset(
        getApiKeyFormDefaultValues(defaultUseAutoGroup && backendHasAuto)
      )
      setInitializedTarget(target)
    }
  }, [
    open,
    capabilitiesPending,
    workbenchEnabled,
    capabilities,
    isUpdate,
    currentRow,
    form,
    defaultUseAutoGroup,
    statusLoading,
    backendHasAuto,
    groupsFetched,
    groupsFetching,
    autoGroupsFetched,
    autoGroupsFetching,
    apiKeyData,
    apiKeyFetched,
    apiKeyFetching,
    availableAutoGroupNames,
    maxAutoGroups,
    initializedTarget,
  ])

  let formTarget = isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
  if (workbenchEnabled) {
    formTarget =
      isUpdate && currentRow ? `wb-update:${currentRow.id}` : 'wb-create'
  }
  const isFormInitialized = initializedTarget === formTarget
  const selectedGroup = form.watch('group')
  const customModels = form.watch('model_limits')

  // Correct group after groups load in native fallback mode only
  useEffect(() => {
    if (workbenchEnabled || groups.length === 0) return
    const currentGroup = selectedGroup
    if (currentGroup && !groups.some((g) => g.value === currentGroup)) {
      const fallback =
        groups.find((g) => g.value === 'default')?.value ??
        groups[0]?.value ??
        ''
      form.setValue('group', fallback)
      if (currentGroup === 'auto') {
        form.setValue('auto_groups', [])
        form.setValue('auto_groups_mode', 'inherit')
        form.setValue('cross_group_retry', false)
      }
    }
  }, [workbenchEnabled, groups, form, selectedGroup])

  const isDirect =
    workbenchEnabled &&
    isDirectCapabilityGroup(selectedGroup || '', capabilities?.groups)

  const maxRateTrimmed = selection.maxRate.trim()
  const maxRateNumeric =
    maxRateTrimmed === '' ? null : Number.parseFloat(maxRateTrimmed)
  const maxRateError =
    workbenchEnabled &&
    !isDirect &&
    maxRateTrimmed !== '' &&
    (!Number.isFinite(maxRateNumeric) || (maxRateNumeric ?? 0) <= 0)
      ? t('Max rate must be greater than 0')
      : null

  const ratePreviewPayload: RatePreviewRequest | null =
    open &&
    workbenchEnabled &&
    capabilities &&
    isFormInitialized &&
    !maxRateError
      ? {
          group: selectedGroup || 'route-cost',
          modality: selection.modality,
          family: selection.family,
          display_tier:
            capabilities.tier_calibration_ready && selection.displayTier
              ? selection.displayTier
              : undefined,
          max_rate: isDirect ? null : maxRateNumeric,
          quality_gate: isDirect ? false : selection.qualityGate,
          sample_model: selection.sampleModel || 'claude-sonnet-4-5',
          include_price_quote: true,
        }
      : null

  const {
    data: ratePreviewData,
    isFetching: ratePreviewFetching,
    isError: ratePreviewError,
  } = useQuery({
    queryKey: ['key-selection-rate-preview', ratePreviewPayload],
    queryFn: () => {
      if (!ratePreviewPayload) {
        throw new Error('Missing rate preview payload')
      }
      return postKeySelectionRatePreview(ratePreviewPayload)
    },
    enabled: ratePreviewPayload !== null,
    retry: false,
    placeholderData: (previousData) => previousData,
    meta: { errorToast: false },
  })

  const syncPresetForNext = useCallback(
    (
      nextGroup: string,
      nextState: Pick<
        WorkbenchSelectionState,
        'qualityGate' | 'modality' | 'family' | 'displayTier' | 'maxRate'
      >
    ) => {
      const matched = matchQuickPreset({
        group: nextGroup,
        qualityGate: nextState.qualityGate,
        modality: nextState.modality,
        family: nextState.family,
        displayTier: nextState.displayTier,
        maxRate: nextState.maxRate,
        customModelsCount: customModels.length,
      })
      return matched
    },
    [customModels.length]
  )

  const handleApplyPreset = useCallback(
    (option: QuickPresetOption) => {
      if (
        option.requiresTierCalibration &&
        !capabilities?.tier_calibration_ready
      ) {
        return
      }
      form.setValue('group', option.group, { shouldDirty: true })
      form.setValue('cross_group_retry', false)
      form.setValue('model_limits', [], { shouldDirty: true })
      setSelection((prev) => ({
        ...prev,
        activeCardId: option.cardId,
        activeOptionId: option.id,
        modality: option.modality,
        family: option.family,
        displayTier: option.displayTier,
        qualityGate: option.qualityGate,
        maxRate: option.maxRate == null ? '' : String(option.maxRate),
        sampleModel: pickSampleModel({
          modality: option.modality,
          family: option.family,
          sampleModelsMap: capabilities?.sample_models,
        }),
        lockedLlmHint: '',
      }))
    },
    [capabilities, form]
  )

  const handleSelectCard = useCallback(
    (cardId: QuickCardId) => {
      if (cardId === 'dsh') {
        const dshOption = QUICK_PRESET_OPTIONS.find(
          (opt) => opt.id === 'dsh-deepseek'
        )
        if (dshOption) {
          handleApplyPreset(dshOption)
        }
        return
      }
      setSelection((prev) => ({
        ...prev,
        activeCardId: prev.activeCardId === cardId ? null : cardId,
      }))
    },
    [handleApplyPreset]
  )

  const handleEnterExpert = useCallback(() => {
    setSelection((prev) => ({
      ...prev,
      activeCardId: null,
      activeOptionId: null,
    }))
  }, [])

  const handleSelectStrategyGroup = useCallback(
    (groupId: string, qualityGate = false) => {
      const nextIsDirect = isDirectCapabilityGroup(
        groupId,
        capabilities?.groups
      )
      form.setValue('group', groupId, { shouldDirty: true })
      form.setValue('cross_group_retry', false)

      if (nextIsDirect) {
        const dshPreset = QUICK_PRESET_OPTIONS.find(
          (opt) => opt.group === groupId
        )
        setSelection((prev) => ({
          ...prev,
          activeCardId: dshPreset?.cardId ?? null,
          activeOptionId: dshPreset?.id ?? null,
          modality: 'llm',
          family: 'deepseek',
          displayTier: '',
          maxRate: '',
          qualityGate: false,
          lockedLlmHint: '',
          sampleModel: pickSampleModel({
            modality: 'llm',
            family: 'deepseek',
            sampleModelsMap: capabilities?.sample_models,
          }),
        }))
        return
      }

      setSelection((prev) => {
        const next = { ...prev, qualityGate }
        const matched = syncPresetForNext(groupId, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [capabilities, form, syncPresetForNext]
  )

  const handleToggleQualityGate = useCallback(
    (checked: boolean) => {
      const group = form.getValues('group') || 'route-cost'
      setSelection((prev) => {
        const next = { ...prev, qualityGate: checked }
        const matched = syncPresetForNext(group, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [form, syncPresetForNext]
  )

  const handleSelectModality = useCallback(
    (modality: KeySelectionModality) => {
      const group = form.getValues('group') || 'route-cost'
      setSelection((prev) => {
        const next = {
          ...prev,
          modality,
          family: 'all' as KeySelectionFamily,
          displayTier: '',
          lockedLlmHint: '',
          sampleModel: pickSampleModel({
            modality,
            family: 'all',
            sampleModelsMap: capabilities?.sample_models,
          }),
        }
        const matched = syncPresetForNext(group, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [capabilities, form, syncPresetForNext]
  )

  const handleSelectFamily = useCallback(
    (family: KeySelectionFamily) => {
      const group = form.getValues('group') || 'route-cost'
      setSelection((prev) => {
        const keepTier = isValidDisplayTier(
          prev.displayTier,
          family,
          prev.modality
        )
        const nextDisplayTier = keepTier ? prev.displayTier : ''
        const next = {
          ...prev,
          family,
          displayTier: nextDisplayTier,
          lockedLlmHint: nextDisplayTier ? prev.lockedLlmHint : '',
          sampleModel: pickSampleModel({
            modality: prev.modality,
            family,
            sampleModelsMap: capabilities?.sample_models,
          }),
        }
        const matched = syncPresetForNext(group, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [capabilities, form, syncPresetForNext]
  )

  const handleSelectDisplayTier = useCallback(
    (displayTier: string) => {
      const group = form.getValues('group') || 'route-cost'
      setSelection((prev) => {
        const shouldLockLlm = Boolean(displayTier) && prev.modality === 'all'
        const nextModality: KeySelectionModality = shouldLockLlm
          ? 'llm'
          : prev.modality
        let nextHint = ''
        if (shouldLockLlm) {
          nextHint = t('Locked to LLM · {{tier}}', { tier: displayTier })
        } else if (displayTier) {
          nextHint = prev.lockedLlmHint
        }
        const next = {
          ...prev,
          modality: nextModality,
          displayTier,
          lockedLlmHint: nextHint,
        }
        const matched = syncPresetForNext(group, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [form, syncPresetForNext, t]
  )

  const handleChangeMaxRate = useCallback(
    (maxRate: string) => {
      const group = form.getValues('group') || 'route-cost'
      setSelection((prev) => {
        const next = { ...prev, maxRate }
        const matched = syncPresetForNext(group, next)
        return {
          ...next,
          activeCardId: matched?.cardId ?? null,
          activeOptionId: matched?.id ?? null,
        }
      })
    },
    [form, syncPresetForNext]
  )

  const handleClearMaxRate = useCallback(() => {
    handleChangeMaxRate('')
  }, [handleChangeMaxRate])

  const onSubmit = async (data: ApiKeyFormValues) => {
    if (workbenchEnabled && capabilities) {
      if (maxRateError) {
        toast.error(maxRateError)
        return
      }
      if (!isUpdate && ratePreviewData?.status === 'unavailable') {
        toast.error(
          t(
            'No available group under current filters. Relax filters before creating.'
          )
        )
        return
      }
    }

    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (workbenchEnabled && capabilities) {
        const groupId = data.group || 'route-cost'
        const mode = isDirectCapabilityGroup(groupId, capabilities.groups)
          ? 'direct'
          : 'routed'
        const scope = buildSelectionScopePayload({
          group: groupId,
          mode,
          modality: selection.modality,
          family: selection.family,
          displayTier: selection.displayTier,
          maxRate: selection.maxRate,
          qualityGate: selection.qualityGate,
          tierCalibrationReady: capabilities.tier_calibration_ready,
        })
        const effectiveModelLimits = mode === 'direct' ? [] : data.model_limits
        const trimmedName = data.name.trim()
        const resolvedBasePayload = {
          ...basePayload,
          group: groupId,
          auto_groups: [],
          cross_group_retry: false,
          model_limits_enabled: effectiveModelLimits.length > 0,
          model_limits: effectiveModelLimits.join(','),
          selection_scope: scope,
        }

        if (isUpdate && currentRow) {
          const finalName =
            trimmedName ||
            generateAutoKeyName({
              group: groupId,
              modality: selection.modality,
              family: selection.family,
              displayTier: scope.display_tier ?? '',
              activeOptionId: selection.activeOptionId,
            })
          const result = await updateApiKey({
            ...resolvedBasePayload,
            name: finalName,
            id: currentRow.id,
          })
          if (result.success) {
            toast.success(t(SUCCESS_MESSAGES.API_KEY_UPDATED))
            onOpenChange(false)
            triggerRefresh()
          } else {
            handleServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
          }
        } else {
          const count = data.tokenCount || 1
          let successCount = 0

          for (let i = 0; i < count; i++) {
            let itemName = ''
            if (trimmedName) {
              itemName =
                i === 0
                  ? trimmedName
                  : `${trimmedName}-${Math.random().toString(36).slice(2, 6)}`
            } else {
              itemName = generateAutoKeyName({
                group: groupId,
                modality: selection.modality,
                family: selection.family,
                displayTier: scope.display_tier ?? '',
                activeOptionId: selection.activeOptionId,
              })
            }

            const result = await createApiKey({
              ...resolvedBasePayload,
              name: itemName,
            })
            if (result.success) {
              successCount++
            } else {
              handleServerError(result, t(ERROR_MESSAGES.CREATE_FAILED))
              break
            }
          }

          if (successCount > 0) {
            toast.success(
              t('Successfully created {{count}} API Key(s)', {
                count: successCount,
              })
            )
            onOpenChange(false)
            triggerRefresh()
          }
        }
        return
      }

      if (isUpdate && currentRow) {
        const result = await updateApiKey({
          ...basePayload,
          id: currentRow.id,
        })
        if (result.success) {
          toast.success(t(SUCCESS_MESSAGES.API_KEY_UPDATED))
          onOpenChange(false)
          triggerRefresh()
        } else {
          handleServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
        }
      } else {
        // Native create mode - handle batch creation
        const count = data.tokenCount || 1
        let successCount = 0

        for (let i = 0; i < count; i++) {
          const result = await createApiKey({
            ...basePayload,
            name:
              i === 0 && data.name
                ? data.name
                : `${data.name || 'default'}-${Math.random().toString(36).slice(2, 8)}`,
          })
          if (result.success) {
            successCount++
          } else {
            handleServerError(result, t(ERROR_MESSAGES.CREATE_FAILED))
            break
          }
        }

        if (successCount > 0) {
          toast.success(
            t('Successfully created {{count}} API Key(s)', {
              count: successCount,
            })
          )
          onOpenChange(false)
          triggerRefresh()
        }
      }
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      setIsSubmitting(false)
    }
  }

  const onInvalid: SubmitErrorHandler<ApiKeyFormValues> = () => {
    toast.error(t('Please fix the highlighted fields before saving'))
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    if (months === 0 && days === 0 && hours === 0) {
      form.setValue('expired_time', null)
      return
    }

    const now = new Date()
    now.setMonth(now.getMonth() + months)
    now.setDate(now.getDate() + days)
    now.setHours(now.getHours() + hours)

    form.setValue('expired_time', now)
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const quotaLabel = t('Quota ({{currency}})', { currency: currencyLabel })
  const quotaPlaceholder = tokensOnly
    ? t('Enter quota in tokens')
    : t('Enter quota in {{currency}}', { currency: currencyLabel })
  const autoGroupsMode = form.watch('auto_groups_mode')
  const unlimitedQuota = form.watch('unlimited_quota')

  const createUnavailableBlocked =
    workbenchEnabled && !isUpdate && ratePreviewData?.status === 'unavailable'
  const submitDisabled =
    !isFormInitialized ||
    isSubmitting ||
    Boolean(maxRateError) ||
    createUnavailableBlocked

  let submitButtonLabel = t('Save changes')
  if (isSubmitting) {
    submitButtonLabel = t('Saving...')
  } else if (workbenchEnabled && !isUpdate) {
    submitButtonLabel = t('Create API Key')
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        className={
          workbenchEnabled
            ? sideWorkbenchContentClassName('zz-workbench')
            : sideDrawerContentClassName('max-w-none sm:!max-w-[620px]')
        }
      >
        <SheetHeader
          className={
            workbenchEnabled
              ? sideWorkbenchHeaderClassName()
              : sideDrawerHeaderClassName()
          }
        >
          <SheetTitle>
            {isUpdate ? t('Update API Key') : t('Create API Key')}
          </SheetTitle>
          <SheetDescription
            className={workbenchEnabled ? 'sr-only' : undefined}
          >
            {isUpdate
              ? t('Update the API key by providing necessary info.')
              : t('Add a new API key by providing necessary info.')}
          </SheetDescription>
        </SheetHeader>
        <Form {...form}>
          <form
            id='api-key-form'
            onSubmit={form.handleSubmit(onSubmit, onInvalid)}
            aria-busy={!isFormInitialized}
            inert={!isFormInitialized || isSubmitting ? true : undefined}
            className={
              workbenchEnabled
                ? sideWorkbenchFormClassName()
                : sideDrawerFormClassName('gap-5')
            }
          >
            {workbenchEnabled && capabilities ? (
              <KeySelectionWorkbench
                form={form}
                capabilities={capabilities}
                selection={selection}
                isDirect={isDirect}
                isUpdate={isUpdate}
                models={models}
                advancedOpen={advancedOpen}
                onAdvancedOpenChange={setAdvancedOpen}
                onSelectCard={handleSelectCard}
                onApplyPreset={handleApplyPreset}
                onEnterExpert={handleEnterExpert}
                onSelectStrategyGroup={handleSelectStrategyGroup}
                onToggleQualityGate={handleToggleQualityGate}
                onSelectModality={handleSelectModality}
                onSelectFamily={handleSelectFamily}
                onSelectDisplayTier={handleSelectDisplayTier}
                onChangeMaxRate={handleChangeMaxRate}
                onClearMaxRate={handleClearMaxRate}
                onSampleModelChange={(sampleModel) =>
                  setSelection((prev) => ({ ...prev, sampleModel }))
                }
                onTogglePriceMode={() =>
                  setSelection((prev) => ({
                    ...prev,
                    priceMode: !prev.priceMode,
                  }))
                }
                onSetExpiry={handleSetExpiry}
                preview={ratePreviewData}
                isPreviewLoading={ratePreviewFetching}
                isPreviewError={ratePreviewError}
                quotaLabel={quotaLabel}
                quotaPlaceholder={quotaPlaceholder}
                tokensOnly={tokensOnly}
                currencyLabel={currencyLabel}
                maxRateError={maxRateError}
              />
            ) : (
              <>
                <SideDrawerSection>
                  <SideDrawerSectionHeader
                    title={t('Basic Information')}
                    description={t('Set API key basic information')}
                    icon={<KeyRound className='size-4' />}
                    iconTone='info'
                  />
                  <FormField
                    control={form.control}
                    name='name'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Name')}</FormLabel>
                        <FormControl>
                          <Input {...field} placeholder={t('Enter a name')} />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='group'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Group')}</FormLabel>
                        <FormControl>
                          <ApiKeyGroupCombobox
                            options={groups}
                            value={field.value}
                            onValueChange={(group) => {
                              field.onChange(group)
                              if (group === 'auto') {
                                form.setValue('cross_group_retry', true, {
                                  shouldDirty: true,
                                })
                                return
                              }
                              form.setValue('cross_group_retry', false, {
                                shouldDirty: true,
                              })
                            }}
                            placeholder={t('Select a group')}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  {selectedGroup === 'auto' && (
                    <FormField
                      control={form.control}
                      name='auto_groups'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Auto group order')}</FormLabel>
                          <FormDescription>
                            {t(
                              'Choose and order the groups this API key will try.'
                            )}
                          </FormDescription>
                          <FormControl>
                            <AutoGroupOrderEditor
                              value={field.value}
                              mode={autoGroupsMode}
                              options={groups}
                              globalOptions={globalAutoGroupOptions}
                              maxCount={maxAutoGroups}
                              onChange={(value) => {
                                form.setValue('auto_groups_mode', value.mode, {
                                  shouldDirty: true,
                                  shouldValidate: false,
                                })
                                form.setValue(
                                  'auto_groups',
                                  value.groups.slice(0, maxAutoGroups),
                                  {
                                    shouldDirty: true,
                                    shouldValidate: true,
                                  }
                                )
                              }}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  )}

                  {selectedGroup === 'auto' && (
                    <FormField
                      control={form.control}
                      name='cross_group_retry'
                      render={({ field }) => (
                        <FormItem className={sideDrawerSwitchItemClassName()}>
                          <div className='flex flex-col gap-0.5'>
                            <FormLabel className='text-sm'>
                              {t('Cross-group retry')}
                            </FormLabel>
                            <FormDescription className='line-clamp-2 text-xs sm:line-clamp-none'>
                              {t(
                                'When enabled, if channels in the current group fail, it will try channels in the next group in order.'
                              )}
                              <RelatedPolicyLink section='routing' />
                            </FormDescription>
                          </div>
                          <FormControl>
                            <Switch
                              checked={!!field.value}
                              onCheckedChange={field.onChange}
                            />
                          </FormControl>
                        </FormItem>
                      )}
                    />
                  )}

                  <FormField
                    control={form.control}
                    name='expired_time'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Expiration Time')}</FormLabel>
                        <div className='grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center'>
                          <FormControl>
                            <DateTimePicker
                              value={field.value ?? undefined}
                              onChange={(date) => field.onChange(date ?? null)}
                              placeholder={t('Never expires')}
                              className='min-w-0 [&_input[type=time]]:w-24 sm:[&_input[type=time]]:w-32'
                            />
                          </FormControl>
                          <div className='grid grid-cols-4 gap-2 sm:flex'>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              className='px-2 text-xs sm:px-3 sm:text-sm'
                              onClick={() => handleSetExpiry(0, 0, 0)}
                            >
                              {t('Never')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              className='px-2 text-xs sm:px-3 sm:text-sm'
                              onClick={() => handleSetExpiry(1, 0, 0)}
                            >
                              {t('1 Month')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              className='px-2 text-xs sm:px-3 sm:text-sm'
                              onClick={() => handleSetExpiry(0, 1, 0)}
                            >
                              {t('1 Day')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              className='px-2 text-xs sm:px-3 sm:text-sm'
                              onClick={() => handleSetExpiry(0, 0, 1)}
                            >
                              {t('1 Hour')}
                            </Button>
                          </div>
                        </div>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  {!isUpdate && (
                    <FormField
                      control={form.control}
                      name='tokenCount'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Quantity')}</FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              min='1'
                              placeholder={t('Number of keys to create')}
                              onChange={(e) =>
                                field.onChange(
                                  Number.parseInt(e.target.value, 10) || 1
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Create multiple API keys at once (random suffix will be added to names)'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  )}
                </SideDrawerSection>

                <SideDrawerSection>
                  <SideDrawerSectionHeader
                    title={t('Quota Settings')}
                    description={t('Set quota amount and limits')}
                    icon={<WalletCards className='size-4' />}
                    iconTone='success'
                  />
                  {!unlimitedQuota && (
                    <FormField
                      control={form.control}
                      name='remain_quota_dollars'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{quotaLabel}</FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              step={tokensOnly ? 1 : 0.01}
                              placeholder={quotaPlaceholder}
                              onChange={(e) =>
                                field.onChange(
                                  Number.parseFloat(e.target.value) || 0
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription>
                            {tokensOnly
                              ? t('Enter the quota amount in tokens')
                              : t('Enter the quota amount in {{currency}}', {
                                  currency: currencyLabel,
                                })}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  )}

                  <FormField
                    control={form.control}
                    name='unlimited_quota'
                    render={({ field }) => (
                      <FormItem className={sideDrawerSwitchItemClassName()}>
                        <div className='flex flex-col gap-0.5'>
                          <FormLabel className='text-sm'>
                            {t('Unlimited Quota')}
                          </FormLabel>
                          <FormDescription className='text-xs'>
                            {t('Enable unlimited quota for this API key')}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                </SideDrawerSection>

                <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                  <SideDrawerSection>
                    <CollapsibleTrigger
                      render={
                        <button
                          type='button'
                          className='hover:bg-muted/40 flex w-full items-center gap-3 rounded-md py-1.5 text-left transition-colors'
                        />
                      }
                    >
                      <SideDrawerSectionHeader
                        className='flex-1'
                        title={t('Advanced Settings')}
                        description={t('Set API key access restrictions')}
                        icon={<Settings2 className='size-4' />}
                      />
                      <ChevronDown
                        className={cn(
                          'text-muted-foreground size-4 shrink-0 transition-transform',
                          advancedOpen && 'rotate-180'
                        )}
                      />
                    </CollapsibleTrigger>
                    <CollapsibleContent>
                      <div className='flex flex-col gap-4 pt-2'>
                        <FormField
                          control={form.control}
                          name='model_limits'
                          render={({ field }) => (
                            <FormItem>
                              <FormLabel>{t('Model Limits')}</FormLabel>
                              <FormControl>
                                <MultiSelect
                                  options={models.map((m) => ({
                                    label: m,
                                    value: m,
                                  }))}
                                  selected={field.value}
                                  onChange={field.onChange}
                                  placeholder={t(
                                    'Select models (empty for allow all)'
                                  )}
                                />
                              </FormControl>
                              <FormDescription>
                                {t(
                                  'Limit which models can be used with this key'
                                )}
                              </FormDescription>
                              <FormMessage />
                            </FormItem>
                          )}
                        />

                        <FormField
                          control={form.control}
                          name='allow_ips'
                          render={({ field }) => (
                            <FormItem>
                              <FormLabel>
                                {t('IP Whitelist (supports CIDR)')}
                              </FormLabel>
                              <FormControl>
                                <Textarea
                                  {...field}
                                  className='min-h-20 resize-none'
                                  placeholder={t(
                                    'One IP per line (empty for no restriction)'
                                  )}
                                  rows={3}
                                />
                              </FormControl>
                              <FormDescription>
                                {t(
                                  'Do not over-trust this feature. IP may be spoofed. Please use with nginx, CDN and other gateways.'
                                )}
                              </FormDescription>
                              <FormMessage />
                            </FormItem>
                          )}
                        />

                        <FormField
                          control={form.control}
                          name='allow_user_quota_query'
                          render={({ field }) => (
                            <FormItem
                              className={sideDrawerSwitchItemClassName()}
                            >
                              <div className='flex flex-col gap-0.5'>
                                <FormLabel className='text-sm'>
                                  {t('Allow querying user quota')}
                                </FormLabel>
                                <FormDescription className='text-xs'>
                                  {t(
                                    "When enabled, this API key can be used to check your account's remaining and used quota."
                                  )}
                                </FormDescription>
                              </div>
                              <FormControl>
                                <Switch
                                  checked={field.value}
                                  onCheckedChange={field.onChange}
                                />
                              </FormControl>
                            </FormItem>
                          )}
                        />
                      </div>
                    </CollapsibleContent>
                  </SideDrawerSection>
                </Collapsible>
              </>
            )}
          </form>
        </Form>
        <SheetFooter
          className={
            workbenchEnabled
              ? sideWorkbenchFooterClassName()
              : sideDrawerFooterClassName()
          }
        >
          <SheetClose
            render={<Button variant='outline' className='w-full sm:w-auto' />}
          >
            {t('Close')}
          </SheetClose>
          <Button
            type='button'
            onClick={form.handleSubmit(onSubmit, onInvalid)}
            disabled={submitDisabled}
            className={cn(
              'w-full sm:w-auto',
              workbenchEnabled && 'zz-workbench-primary-btn'
            )}
          >
            {submitButtonLabel}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
