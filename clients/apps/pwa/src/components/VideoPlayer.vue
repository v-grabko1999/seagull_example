<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { useChat } from '../stores/chat'

const chat = useChat()
const video = ref<HTMLVideoElement>()
const bytes = ref(0)
const done = ref(false)
const error = ref('')
const controller = new AbortController()
const { signal } = controller
const codec = 'video/mp4; codecs="avc1.42C01F"'
let url = ''

function next(target: EventTarget, event: string) {
  return new Promise<void>((resolve, reject) => {
    const cleanup = () => {
      target.removeEventListener(event, success)
      target.removeEventListener('error', fail)
      signal.removeEventListener('abort', fail)
    }
    function success() { cleanup(); resolve() }
    function fail() { cleanup(); reject(new Error('The video stream was interrupted')) }
    target.addEventListener(event, success)
    target.addEventListener('error', fail)
    signal.addEventListener('abort', fail)
  })
}

async function receive(append: (chunk: Uint8Array) => Promise<void>) {
  const stream = await chat.openVideo(signal)
  try {
    await stream.closeWrite()
    while (!signal.aborted) {
      const chunk = await stream.read()
      if (chunk === null) break
      await append(chunk)
    }
    if (!signal.aborted && Number((await stream.result()).Bytes) !== bytes.value)
      throw new Error('The video download was incomplete')
  } finally {
    stream.close()
  }
}

onMounted(async () => {
  const el = video.value!
  try {
    if (!window.MediaSource?.isTypeSupported(codec))
      throw new Error('Playback requires MediaSource and H.264 support')
    const source = new MediaSource()
    const opened = next(source, 'sourceopen')
    url = URL.createObjectURL(source)
    el.src = url
    await opened
    signal.throwIfAborted()
    const buffer = source.addSourceBuffer(codec)
    source.duration = 24
    await receive(async (chunk) => {
      signal.throwIfAborted()
      buffer.appendBuffer(new Uint8Array(chunk))
      await next(buffer, 'updateend')
      bytes.value += chunk.byteLength
    })
    if (!signal.aborted) {
      source.endOfStream()
      done.value = true
    }
  } catch (e) {
    if (!signal.aborted) error.value = e instanceof Error ? e.message : String(e)
  }
})

onBeforeUnmount(() => {
  controller.abort()
  video.value?.removeAttribute('src')
  video.value?.load()
  if (url) URL.revokeObjectURL(url)
})
</script>

<template>
  <div class="player">
    <div class="caption">
      <v-icon icon="mdi-movie-open-outline" size="18" />
      <strong>Coastline</strong>
      <small>{{ done ? 'Received' : bytes ? 'RPC' : 'Connecting…' }}
        {{ bytes ? Math.round(bytes / 1024) + ' KiB' : '' }}</small>
      <v-btn icon="mdi-close" variant="text" size="small" aria-label="Close video" @click="$emit('close')" />
    </div>
    <div v-if="error" role="alert">{{ error }}</div>
    <video v-show="!error" ref="video" muted autoplay playsinline controls aria-label="Coastline" />
  </div>
</template>

<style scoped>
.player { background: #062732; color: white; }
.caption { display: flex; align-items: center; padding: 2px 10px 2px 18px; gap: 9px; }
.caption small { margin-left: auto; color: #a7e0d9; font-variant-numeric: tabular-nums; }
video { display: block; width: 100%; height: min(34dvh, 56vw); background: #031b23; }
</style>
