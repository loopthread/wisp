<script setup lang="ts">
import { computed } from 'vue'
import type { LightDTO, PatchDTO } from '../../bindings/wisp'
import { clampedKelvin, kelvin, kelvinRange, pct, toMirek } from '../hue'

const props = defineProps<{
  light: LightDTO
  disabled?: boolean
}>()

const emit = defineEmits<{
  patch: [patch: Partial<PatchDTO>]
  toggle: []
}>()

const range = computed(() => kelvinRange([props.light]))
const patchRGB = (hex: string) => {
  const value = hex.replace('#', '')
  emit('patch', {
    HasRGB: true,
    R: parseInt(value.slice(0, 2), 16),
    G: parseInt(value.slice(2, 4), 16),
    B: parseInt(value.slice(4, 6), 16),
  })
}
</script>

<template>
  <article class="light-card" :class="{ 'is-off': !light.On }">
    <div class="light-head">
      <span class="dot" :class="{ on: light.On }" aria-hidden="true"></span>
      <span class="lname" :title="light.Name">{{ light.Name }}</span>
      <button class="mini" :disabled="disabled" @click="emit('toggle')">
        {{ light.On ? 'Off' : 'On' }}
      </button>
    </div>

    <label v-if="light.SupportsDimming" class="ctl small-ctl">
      <span>Brightness <b>{{ Math.round(light.Brightness) }}%</b></span>
      <input
        type="range"
        min="1"
        max="100"
        step="1"
        :value="Math.round(light.Brightness)"
        :disabled="disabled"
        :style="{ '--fill': pct(light.Brightness, 1, 100) + '%' }"
        @change="emit('patch', { HasBrightness: true, Brightness: Number(($event.target as HTMLInputElement).value) })"
      />
    </label>

    <label v-if="light.SupportsTemp && light.HasTemp && light.Mirek > 0" class="ctl small-ctl">
      <span>Temperature <b>{{ kelvin(light.Mirek) }}K</b></span>
      <input
        class="temp-range"
        type="range"
        :min="range.minK"
        :max="range.maxK"
        step="1"
        :value="clampedKelvin(light.Mirek, range.minK, range.maxK)"
        :disabled="disabled"
        @change="emit('patch', { HasMirek: true, Mirek: toMirek(Number(($event.target as HTMLInputElement).value)) })"
      />
    </label>

    <div v-if="light.SupportsColor" class="ctl small-ctl color-control">
      <span>Colour</span>
      <input
        type="color"
        :value="light.ColorHex || '#FFD9A3'"
        :aria-label="`Colour for ${light.Name}`"
        :disabled="disabled"
        @change="patchRGB(($event.target as HTMLInputElement).value)"
      />
    </div>
  </article>
</template>

<style scoped>
.light-card {
  min-width: 0;
  padding: 0.85rem 0.95rem;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel);
  animation: wisp-enter 0.35s ease both;
  transition: border-color 0.2s ease, background 0.2s ease, transform 0.2s ease;
}

.light-card:hover {
  border-color: var(--accent-border);
  background: var(--panel-strong);
  transform: translateY(-1px);
}

.light-card.is-off {
  background: rgba(255, 255, 255, 0.02);
}

.light-head {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  min-width: 0;
}

.lname {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ctl {
  display: block;
  margin: 0.75rem 0 0;
}

.ctl span {
  display: flex;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.45rem;
  color: var(--muted);
  font-size: 0.82rem;
}

.ctl b {
  color: var(--text);
  font-weight: 600;
}

input[type='range'] {
  -webkit-appearance: none;
  appearance: none;
  width: 100%;
  height: 6px;
  margin: 0;
  border-radius: 999px;
  cursor: pointer;
  background: linear-gradient(90deg, var(--accent) var(--fill, 50%), rgba(255, 255, 255, 0.14) var(--fill, 50%));
}

input[type='range']::-webkit-slider-thumb {
  -webkit-appearance: none;
  appearance: none;
  width: 18px;
  height: 18px;
  border: 2px solid var(--accent);
  border-radius: 50%;
  background: #fff6e8;
  box-shadow: 0 0 10px rgba(255, 190, 110, 0.5);
  transition: transform 0.15s ease;
}

input[type='range']::-webkit-slider-thumb:hover {
  transform: scale(1.12);
}

input[type='range']::-moz-range-thumb {
  width: 16px;
  height: 16px;
  border: 2px solid var(--accent);
  border-radius: 50%;
  background: #fff6e8;
  box-shadow: 0 0 10px rgba(255, 190, 110, 0.5);
}

input[type='range']::-moz-range-track {
  height: 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.14);
}

input[type='range']::-moz-range-progress {
  height: 6px;
  border-radius: 999px;
  background: var(--accent);
}

input[type='range']:disabled {
  cursor: default;
  opacity: 0.45;
}

.temp-range {
  background: linear-gradient(90deg, #ff9e4a, #fff6e8 52%, #9ccfff) !important;
}

.color-control {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.color-control span {
  margin: 0;
}

input[type='color'] {
  -webkit-appearance: none;
  appearance: none;
  width: 34px;
  height: 34px;
  padding: 0;
  border: 2px solid var(--border-strong);
  border-radius: 50%;
  background: transparent;
  cursor: pointer;
  transition: transform 0.15s ease, border-color 0.15s ease;
}

input[type='color']:hover:not(:disabled) {
  border-color: var(--accent);
  transform: scale(1.08);
}

input[type='color']:disabled {
  cursor: default;
  opacity: 0.45;
}

input[type='color']::-webkit-color-swatch-wrapper {
  padding: 2px;
}

input[type='color']::-webkit-color-swatch {
  border: 0;
  border-radius: 50%;
}

input[type='color']::-moz-color-swatch {
  border: 0;
  border-radius: 50%;
}

button.mini {
  padding: 0.22rem 0.7rem;
  font-size: 0.78rem;
}

.dot {
  width: 9px;
  height: 9px;
  flex: none;
  border-radius: 50%;
  background: #777b86;
}

.dot.on {
  background: var(--accent);
  box-shadow: 0 0 9px rgba(255, 190, 110, 0.72);
}

@keyframes wisp-enter {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: none; }
}
</style>
