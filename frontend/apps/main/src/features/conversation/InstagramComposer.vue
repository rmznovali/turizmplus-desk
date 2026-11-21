<template>
  <div>
    <div
      v-if="messageType !== 'private_note' && !windowOpen"
      class="mx-2 mt-2 box p-3 flex items-start gap-2 text-sm border-destructive/40 bg-destructive/5"
    >
      <TriangleAlert class="size-4 mt-0.5 text-destructive shrink-0" />
      <div>
        <p class="font-medium">{{ $t('conversation.instagram.windowClosed.title') }}</p>
        <p class="text-muted-foreground">
          {{ $t('conversation.instagram.windowClosed.description') }}
        </p>
      </div>
    </div>
    <div
      v-else-if="messageType !== 'private_note' && windowClosingSoon"
      class="mx-2 mt-2 box px-3 py-2 flex items-center gap-2 text-sm border-border"
    >
      <Lightbulb class="size-4 text-muted-foreground shrink-0" />
      <span>{{ $t('conversation.instagram.windowClosing', { time: windowExpiresIn }) }}</span>
    </div>

    <ReplyBox v-model:messageType="messageType" />
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Lightbulb, TriangleAlert } from 'lucide-vue-next'
import ReplyBox from './ReplyBox.vue'
import { useConversationStore } from '@main/stores/conversation'
import {
  instagramWindowRemainingMs,
  isInstagramWindowClosingSoon,
  isInstagramWindowOpen,
  formatWindowRemaining
} from './instagramWindow.js'

const { t } = useI18n()
const conversationStore = useConversationStore()
const messageType = ref('reply')

const nowTick = ref(Date.now())
let tickerHandle = setInterval(() => {
  nowTick.value = Date.now()
}, 60_000)
onBeforeUnmount(() => {
  if (tickerHandle) {
    clearInterval(tickerHandle)
    tickerHandle = null
  }
})

const windowOpen = computed(() => isInstagramWindowOpen(conversationStore.current, nowTick.value))
const windowClosingSoon = computed(() =>
  isInstagramWindowClosingSoon(conversationStore.current, nowTick.value)
)
const windowExpiresIn = computed(() =>
  formatWindowRemaining(instagramWindowRemainingMs(conversationStore.current, nowTick.value), t)
)
</script>
