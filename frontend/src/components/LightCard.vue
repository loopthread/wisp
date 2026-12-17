<script setup lang="ts">
import { computed } from 'vue'
import type { LightDTO, PatchDTO } from '../../bindings/wisp'
import { clampedKelvin, kelvinRange, toMirek } from '../hue'
import RangeControl from './RangeControl.vue'
import ToggleSwitch from './ToggleSwitch.vue'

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
  <article class="light-card" :class="{ 'is-on': light.On, 'is-off': !light.On }">
    <div class="light-head">
      <span class="dot" :class="{ on: light.On }" aria-hidden="true"></span>
      <span class="lname" :title="light.Name">{{ light.Name }}</span>
      <span class="light-state" :class="{ on: light.On }">{{ light.On ? 'On' : 'Off' }}</span>
      <ToggleSwitch
        :checked="light.On"
        :disabled="disabled"
        :label="`Turn ${light.Name} ${light.On ? 'off' : 'on'}`"
        @change="emit('toggle')"
      />
    </div>

    <RangeControl
      v-if="light.SupportsDimming"
      label="Brightness"
      :value="Math.round(light.Brightness)"
      :min="1"
      :max="100"
      unit="%"
      :disabled="disabled"
      @change="emit('patch', { HasBrightness: true, Brightness: $event })"
    />

    <RangeControl
      v-if="light.SupportsTemp && light.HasTemp && light.Mirek > 0"
      label="Temperature"
      :value="clampedKelvin(light.Mirek, range.minK, range.maxK)"
      :min="range.minK"
      :max="range.maxK"
      unit="K"
      temperature
      :disabled="disabled"
      @change="emit('patch', { HasMirek: true, Mirek: toMirek($event) })"
    />

    <div v-if="light.SupportsColor" class="color-control">
      <span>Colour</span>
      <input
        type="color"
        :value="light.ColorHex || '#A6F0FF'"
        :aria-label="`Colour for ${light.Name}`"
        :title="`Colour for ${light.Name}`"
        :disabled="disabled"
        @change="patchRGB(($event.target as HTMLInputElement).value)"
      />
    </div>
  </article>
</template>

<style scoped>
.light-card {
  min-width: 0;
  padding: 0.78rem 0.9rem 0.85rem;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel);
  animation: wisp-enter 0.35s ease both;
  transition: border-color 0.2s ease, background 0.2s ease;
}

.light-card:hover {
  border-color: var(--border-strong);
  background: var(--panel-strong);
}

.light-card.is-on {
  border-color: rgba(95, 210, 251, 0.24);
  background: linear-gradient(180deg, rgba(95, 210, 251, 0.06), rgba(255, 255, 255, 0.025));
}

.light-card.is-on:hover {
  border-color: var(--accent-border);
}

.light-card.is-off {
  background: rgba(255, 255, 255, 0.022);
}

.light-card.is-off:hover {
  background: rgba(255, 255, 255, 0.035);
}

.light-head {
  display: flex;
  align-items: center;
  gap: 0.55rem;
  min-width: 0;
}

.lname {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  font-size: 0.88rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.light-card.is-off .lname {
  color: #c7d6dd;
}

.light-state {
  flex: none;
  min-width: 1.75em;
  color: var(--muted);
  font-size: 0.74rem;
  font-weight: 600;
  text-align: right;
}

.light-state.on {
  color: var(--accent-bright);
}

.color-control {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-top: 0.85rem;
  color: var(--muted);
  font-size: 0.83rem;
}

@keyframes wisp-enter {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: none; }
}
</style>
