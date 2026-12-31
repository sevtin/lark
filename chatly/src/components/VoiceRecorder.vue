<script setup lang="ts">
import { ref, onUnmounted } from 'vue'
import { NButton, NPopover, useMessage } from 'naive-ui'
import { Mic, Square, X } from '@lucide/vue'
const emit = defineEmits<{ recorded: [file: File, duration: number] }>(),
  toast = useMessage(),
  recording = ref(false),
  seconds = ref(0),
  busy = ref(false)
let recorder: MediaRecorder | null = null,
  stream: MediaStream | null = null,
  timer: ReturnType<typeof setInterval> | undefined,
  discard = false,
  disposed = false
function cleanup() {
  clearInterval(timer)
  stream?.getTracks().forEach((track) => track.stop())
  stream = null
  recording.value = false
}
async function start() {
  if (disposed || recording.value || busy.value) return
  busy.value = true
  try {
    if (!navigator.mediaDevices?.getUserMedia || !globalThis.MediaRecorder)
      throw new Error('当前环境不支持录音，请使用 HTTPS 或上传音频文件')
    const acquired = await navigator.mediaDevices.getUserMedia({ audio: true })
    // Permission may finish after this recorder's conversation has been left.
    if (disposed) {
      acquired.getTracks().forEach((track) => track.stop())
      return
    }
    stream = acquired
    recorder = new MediaRecorder(stream)
    const chunks: BlobPart[] = []
    discard = false
    seconds.value = 0
    recorder.ondataavailable = (event) => {
      if (event.data.size) chunks.push(event.data)
    }
    recorder.onstop = () => {
      const mime = recorder?.mimeType || 'audio/webm',
        duration = seconds.value
      cleanup()
      if (!discard && chunks.length && duration >= 1)
        emit(
          'recorded',
          new File(chunks, `语音-${Date.now()}.${mime.includes('mp4') ? 'm4a' : 'webm'}`, {
            type: mime,
          }),
          duration * 1000,
        )
      else if (!discard) toast.info('录音时间太短，请再说几句')
    }
    recorder.start()
    recording.value = true
    timer = setInterval(() => {
      seconds.value++
      if (seconds.value >= 180) stop(false)
    }, 1000)
  } catch (e) {
    cleanup()
    if (!disposed) toast.error((e as Error).message)
  } finally {
    busy.value = false
  }
}
function stop(cancel: boolean) {
  discard = cancel
  if (recorder?.state === 'recording') recorder.stop()
  else cleanup()
}
onUnmounted(() => {
  disposed = true
  stop(true)
})
</script>
<template>
  <n-popover :show="recording" placement="top" class="ui-responsive-popover">
    <template #trigger>
      <n-button
        quaternary
        :loading="busy"
        :type="recording ? 'error' : 'default'"
        aria-label="录制语音"
        title="录制语音"
        @click="recording ? stop(true) : start()"
      >
        <Mic :size="20" />
      </n-button>
    </template>
    <div class="voice-controls">
      <span class="record-dot"></span>
      <b>正在录音 {{ Math.floor(seconds / 60) }}:{{ String(seconds % 60).padStart(2, '0') }}</b>
      <n-button size="small" quaternary @click="stop(true)">
        <X :size="15" />
        取消
      </n-button>
      <n-button size="small" type="primary" @click="stop(false)">
        <Square :size="12" />
        发送录音
      </n-button>
    </div>
  </n-popover>
</template>
