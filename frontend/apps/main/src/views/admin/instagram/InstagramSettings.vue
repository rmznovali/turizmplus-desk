<template>
  <AdminSplitLayout>
    <template #content>
      <LoadingOverlay :loading="isLoading">
        <InstagramSettingsForm
          :submitForm="submitForm"
          :initial-values="initialValues"
          :webhook-url="webhookUrl"
          :redirect-url="redirectUrl"
        />
      </LoadingOverlay>
    </template>
    <template #help>
      <p>{{ $t('admin.instagram.help') }}</p>
    </template>
  </AdminSplitLayout>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingOverlay from '@/components/layout/LoadingOverlay.vue'
import InstagramSettingsForm from '@/features/admin/instagram/InstagramSettingsForm.vue'
import AdminSplitLayout from '@/layouts/admin/AdminSplitLayout.vue'
import { useEmitter } from '@main/composables/useEmitter.js'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@/api'

const { t } = useI18n()
const emitter = useEmitter()
const initialValues = ref({})
const webhookUrl = ref('')
const redirectUrl = ref('')
const isLoading = ref(false)

const load = async () => {
  const data = (await api.getInstagramSettings()).data.data
  webhookUrl.value = data.webhook_url
  redirectUrl.value = data.redirect_url
  initialValues.value = {
    app_id: data['instagram.app_id'],
    app_secret: data['instagram.app_secret'],
    webhook_verify_token: data['instagram.webhook_verify_token']
  }
}

onMounted(async () => {
  isLoading.value = true
  try {
    await load()
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
})

const submitForm = async (values) => {
  // A secret that still shows the mask means "unchanged".
  const secret = (v) => (v?.includes('•') ? '' : v || '')
  await api.updateInstagramSettings({
    'instagram.app_id': values.app_id,
    'instagram.app_secret': secret(values.app_secret),
    'instagram.webhook_verify_token': secret(values.webhook_verify_token)
  })
  // The save is done. A failed reload must not look like a failed save.
  load().catch(() => {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('admin.instagram.reloadFailed') })
  })
}
</script>
