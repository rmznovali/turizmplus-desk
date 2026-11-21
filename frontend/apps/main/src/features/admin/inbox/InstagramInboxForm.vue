<template>
  <div class="space-y-6 w-full max-w-xl">
    <p v-if="isNewForm && configured === false" class="text-sm text-muted-foreground">
      {{ $t('admin.inbox.instagram.notConfigured') }}
      <router-link :to="{ name: 'instagram-settings' }" class="underline">
        {{ $t('admin.instagram.title') }}
      </router-link>
    </p>
    <Button type="button" :disabled="isLoading || configured !== true" @click="connect">
      {{ $t('admin.inbox.instagram.connect') }}
    </Button>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { Button } from '@shared-ui/components/ui/button'
import api from '@/api'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { useEmitter } from '@/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'

defineProps({
  isNewForm: { type: Boolean, default: false }
})

const emitter = useEmitter()
const configured = ref(null)
const isLoading = ref(false)

const showError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(error).message
  })

onMounted(async () => {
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
    isLoading.value = true
    const resp = await api.startInstagramConnect({ flow_type: 'new_inbox' })
    window.location.href = resp.data.data
  } catch (error) {
    showError(error)
    isLoading.value = false
  }
}
</script>
