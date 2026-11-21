<template>
  <form @submit="onSubmit" novalidate class="space-y-6 w-full">
    <FormField v-slot="{ field }" name="app_id">
      <FormItem>
        <FormLabel>{{ t('admin.instagram.appID') }}</FormLabel>
        <FormControl>
          <Input type="text" inputmode="numeric" v-bind="field" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ field }" name="app_secret">
      <FormItem>
        <FormLabel>{{ t('admin.instagram.appSecret') }}</FormLabel>
        <FormControl>
          <Input type="password" autocomplete="off" v-bind="field" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ field }" name="webhook_verify_token">
      <FormItem>
        <FormLabel>{{ t('admin.instagram.verifyToken') }}</FormLabel>
        <div class="flex items-center gap-2">
          <FormControl>
            <Input type="text" autocomplete="off" v-bind="field" />
          </FormControl>
          <CopyButton v-if="copyableToken" :text="copyableToken" />
          <Button type="button" variant="outline" @click="generateToken">
            {{ t('admin.instagram.verifyToken.generate') }}
          </Button>
        </div>
        <FormMessage />
      </FormItem>
    </FormField>

    <div class="space-y-2">
      <Label class="text-muted-foreground">{{ t('admin.instagram.webhookURL') }}</Label>
      <div class="flex items-center gap-2">
        <Input :model-value="webhookUrl" readonly class="font-mono text-xs" />
        <CopyButton :text="webhookUrl" />
      </div>
    </div>

    <div class="space-y-2">
      <Label class="text-muted-foreground">{{ t('admin.instagram.redirectURL') }}</Label>
      <div class="flex items-center gap-2">
        <Input :model-value="redirectUrl" readonly class="font-mono text-xs" />
        <CopyButton :text="redirectUrl" />
      </div>
    </div>

    <Button type="submit" :is-loading="formLoading" :disabled="formLoading">
      {{ t('globals.messages.save') }}
    </Button>
  </form>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { useI18n } from 'vue-i18n'
import { createFormSchema } from './instagramSettingsSchema.js'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage
} from '@shared-ui/components/ui/form/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import { Label } from '@shared-ui/components/ui/label'
import { Button } from '@shared-ui/components/ui/button/index.js'
import CopyButton from '@/components/button/CopyButton.vue'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useEmitter } from '@main/composables/useEmitter.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'

const { t } = useI18n()
const emitter = useEmitter()
const formLoading = ref(false)

const props = defineProps({
  initialValues: { type: Object, default: () => ({}) },
  webhookUrl: { type: String, default: '' },
  redirectUrl: { type: String, default: '' },
  submitForm: { type: Function, required: true }
})

const form = useForm({
  validationSchema: toTypedSchema(createFormSchema(t))
})

// After a save the server sends the token back masked. Keep the one typed or generated here visible until the page reloads, so it can be pasted into Meta.
const keptToken = ref('')
const copyableToken = computed(() => {
  const v = form.values.webhook_verify_token || ''
  return v && !v.includes('•') ? v : ''
})

const generateToken = () => {
  const bytes = crypto.getRandomValues(new Uint8Array(24))
  form.setFieldValue(
    'webhook_verify_token',
    Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  )
}

const onSubmit = form.handleSubmit(async (values) => {
  try {
    formLoading.value = true
    await props.submitForm(values)
    keptToken.value = copyableToken.value
    if (keptToken.value) form.setFieldValue('webhook_verify_token', keptToken.value)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    formLoading.value = false
  }
})

watch(
  () => props.initialValues,
  (values) => {
    if (Object.keys(values).length === 0) return
    form.setValues(
      keptToken.value ? { ...values, webhook_verify_token: keptToken.value } : values,
      false
    )
  },
  { deep: true }
)
</script>
