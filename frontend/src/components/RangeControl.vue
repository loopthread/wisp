<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { pct } from '../hue'

const props = withDefaults(defineProps<{
  label: string
  value: number
  min: number
  max: number
  step?: number
  unit?: string
  temperature?: boolean
  disabled?: boolean
}>(), {
  step: 1,
  unit: '',
  temperature: false,
  disabled: false,
})

const emit = defineEmits<{
  change: [value: number]
}>()

// Preview drag motion locally so the fill and read-out track the thumb
// smoothly; the backend write still happens once on release (`change`).
const draft = ref<number | null>(null)
const current = computed(() => draft.value ?? props.value)
const fill = computed(() => pct(current.value, props.min, props.max))
const display = computed(() => `${Math.round(current.value)}${props.unit}`)

watch(() => props.value, (value) => {
  if (draft.value !== null && !props.disabled && Math.round(value) === Math.round(draft.value)) {
    draft.value = null
  }
})

watch(() => props.disabled, (disabled, wasDisabled) => {
  if (!disabled && wasDisabled) draft.value = null
})

function onInput(event: Event) {
  draft.value = Number((event.target as HTMLInputElement).value)
}

function onChange(event: Event) {
  const value = Number((event.target as HTMLInputElement).value)
  draft.value = value
  emit('change', value)
}
</script>

<template>
  <label class="range-control" :class="{ disabled }">
    <span class="range-head">
      <span>{{ label }}</span>
      <b>{{ display }}</b>
    </span>
    <input
      type="range"
      :min="min"
      :max="max"
      :step="step"
      :value="current"
      :disabled="disabled"
      :class="{ temperature }"
      :style="{ '--fill': fill + '%' }"
      :aria-label="label"
      @input="onInput"
      @change="onChange"
    />
  </label>
</template>

<style scoped>
.range-control {
  display: block;
  margin: 0.88rem 0 0;
}

.range-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.35rem;
  color: var(--muted);
  font-size: 0.83rem;
  line-height: 1.35;
}

.range-head b {
  color: var(--text);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

input[type='range'] {
  -webkit-appearance: none;
  appearance: none;
  display: block;
  width: 100%;
  height: 22px;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
}

input[type='range']:disabled {
  cursor: default;
  opacity: 0.42;
}

input[type='range']:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
  border-radius: 999px;
}

input[type='range']::-webkit-slider-runnable-track {
  height: 6px;
  border-radius: 999px;
  background: linear-gradient(90deg, var(--accent) var(--fill, 50%), rgba(255, 255, 255, 0.13) var(--fill, 50%));
}

input[type='range'].temperature::-webkit-slider-runnable-track {
  background: linear-gradient(90deg, #ff9e4a 0%, #fff6e8 52%, #9ccfff 100%);
}

input[type='range']::-webkit-slider-thumb {
  -webkit-appearance: none;
  appearance: none;
  width: 18px;
  height: 18px;
  margin-top: -6px;
  border: 2px solid var(--accent);
  border-radius: 50%;
  background: #eafeff;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.4), 0 0 10px rgba(95, 210, 251, 0.5);
  transition: transform 0.15s ease, box-shadow 0.15s ease;
}

input[type='range']:hover:not(:disabled)::-webkit-slider-thumb {
  transform: scale(1.08);
}

input[type='range']:active:not(:disabled)::-webkit-slider-thumb {
  transform: scale(1.14);
  box-shadow: 0 1px 5px rgba(0, 0, 0, 0.45), 0 0 14px rgba(95, 210, 251, 0.65);
}

input[type='range']::-moz-range-track {
  height: 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.13);
}

input[type='range']::-moz-range-progress {
  height: 6px;
  border-radius: 999px;
  background: var(--accent);
}

input[type='range'].temperature::-moz-range-track {
  background: linear-gradient(90deg, #ff9e4a 0%, #fff6e8 52%, #9ccfff 100%);
}

input[type='range'].temperature::-moz-range-progress {
  background: transparent;
}

input[type='range']::-moz-range-thumb {
  width: 14px;
  height: 14px;
  border: 2px solid var(--accent);
  border-radius: 50%;
  background: #eafeff;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.4), 0 0 10px rgba(95, 210, 251, 0.5);
  transition: transform 0.15s ease, box-shadow 0.15s ease;
}

input[type='range']:hover:not(:disabled)::-moz-range-thumb {
  transform: scale(1.08);
}
</style>
