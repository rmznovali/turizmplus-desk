<template>
  <form v-if="!isNewForm" @submit="onSubmit" class="space-y-6 w-full">
    <div
      v-if="initialValues?.token_invalid"
      class="box border-destructive/40 bg-destructive/5 p-3 text-sm flex items-start gap-2"
    >
      <TriangleAlert class="size-4 mt-0.5 text-destructive shrink-0" />
      <span>{{ $t('admin.inbox.instagram.tokenInvalid') }}</span>
    </div>

    <div class="box p-4 space-y-3 text-sm">
      <div>
        <div class="text-muted-foreground">{{ $t('admin.inbox.instagram.account') }}</div>
        <div>@{{ initialValues?.config?.username }}</div>
      </div>
      <div v-if="showTokenExpiry">
        <div class="text-muted-foreground">{{ $t('admin.inbox.instagram.tokenExpires') }}</div>
        <div>{{ tokenExpiresAt }}</div>
      </div>
      <Button type="button" variant="outline" :disabled="isLoading || connecting" @click="connect">
        {{ $t('globals.terms.reconnect') }}
      </Button>
    </div>

    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>{{ $t('globals.terms.name') }}</FormLabel>
        <FormControl>
          <Input type="text" placeholder="" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField, handleChange }" name="enabled">
      <FormItem>
        <SwitchField
          :title="$t('globals.terms.enabled')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField, handleChange }" name="prompt_tags_on_reply">
      <FormItem>
        <SwitchField
          :title="$t('admin.inbox.promptTagsOnReply')"
          :description="$t('admin.inbox.promptTagsOnReply.description')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField, handleChange }" name="csat_enabled">
      <FormItem>
        <SwitchField
          :title="$t('admin.inbox.csatSurveys')"
          :description="$t('admin.inbox.csatSurveys.description_1')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <div class="max-w-xl">
      <FormField v-slot="{ componentField }" name="reopen_window_hours">
        <FormItem>
          <FormLabel>{{ $t('admin.inbox.whatsapp.reopenWindow') }}</FormLabel>
          <FormControl>
            <Input type="number" min="0" placeholder="48" v-bind="componentField" />
          </FormControl>
          <FormDescription>
            {{ $t('admin.inbox.whatsapp.reopenWindow.description') }}
          </FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </div>

    <Button type="submit" :is-loading="isLoading" :disabled="isLoading">
      {{ $t('globals.messages.save') }}
    </Button>
  </form>

  <div v-else class="space-y-6 w-full max-w-xl">
    <p v-if="configured === false" class="text-sm text-muted-foreground">
      {{ $t('admin.inbox.instagram.notConfigured') }}
      <router-link :to="{ name: 'instagram-settings' }" class="underline">
        {{ $t('admin.instagram.title') }}
      </router-link>
    </p>
    <Button type="button" :disabled="isLoading || connecting || configured !== true" @click="connect">
      {{ $t('admin.inbox.instagram.connect') }}
    </Button>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { useI18n } from 'vue-i18n'
import { TriangleAlert } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input/index.js'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  FormDescription
} from '@shared-ui/components/ui/form/index.js'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import api from '@/api'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { useEmitter } from '@/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { createFormSchema } from './instagramFormSchema.js'

const props = defineProps({
  isNewForm: { type: Boolean, default: false },
  initialValues: { type: Object, default: () => ({}) },
  submitForm: { type: Function, default: () => {} },
  isLoading: { type: Boolean, default: false }
})

const { t } = useI18n()
const emitter = useEmitter()
const configured = ref(null)
const connecting = ref(false)

const tokenExpiresAt = computed(() => {
  const at = props.initialValues?.config?.token_expires_at
  return at ? formatFullTimestamp(new Date(at)) : ''
})

// The renewal date means nothing while the connection is broken or the inbox is off.
const showTokenExpiry = computed(
  () =>
    !!tokenExpiresAt.value &&
    !props.initialValues?.token_invalid &&
    props.initialValues?.enabled !== false
)

const form = useForm({
  validationSchema: computed(() => toTypedSchema(createFormSchema(t))),
  initialValues: {
    name: '',
    enabled: true,
    csat_enabled: false,
    prompt_tags_on_reply: false,
    reopen_window_hours: 0
  }
})

const onSubmit = form.handleSubmit(async (values) => {
  await props.submitForm(values)
})

watch(
  () => props.initialValues,
  (newValues) => {
    if (props.isNewForm || !newValues || Object.keys(newValues).length === 0) {
      return
    }
    form.setValues(
      { ...newValues, reopen_window_hours: newValues.reopen_window_hours ?? 0 },
      false
    )
  },
  { deep: true, immediate: true }
)

const showError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(error).message
  })

onMounted(async () => {
  if (!props.isNewForm) return
  try {
    const resp = await api.getInstagramConnectStatus()
    configured.value = resp.data.data.configured
  } catch (error) {
    configured.value = false
    showError(error)
  }
})

const connect = async () => {
  try {
    connecting.value = true
    const data = props.isNewForm
      ? { flow_type: 'new_inbox' }
      : { flow_type: 'reconnect', inbox_id: props.initialValues.id }
    const resp = await api.startInstagramConnect(data)
    window.location.href = resp.data.data
  } catch (error) {
    showError(error)
    connecting.value = false
  }
}
</script>
