<script setup lang="ts">
const props = withDefaults(defineProps<{
  checked: boolean
  disabled?: boolean
  label?: string
}>(), {
  disabled: false,
  label: '',
})

const emit = defineEmits<{
  change: [value: boolean]
}>()

function toggle() {
  if (!props.disabled) emit('change', !props.checked)
}
</script>

<template>
  <button
    type="button"
    class="toggle"
    :class="{ on: checked }"
    role="switch"
    :aria-checked="checked"
    :aria-label="label || undefined"
    :disabled="disabled"
    @click="toggle"
  >
    <span class="knob" aria-hidden="true"></span>
  </button>
</template>

<style scoped>
.toggle {
  display: inline-flex;
  flex: none;
  align-items: center;
  width: 38px;
  height: 22px;
  padding: 2px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.06);
  cursor: pointer;
  transition: background 0.18s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.toggle:hover:not(:disabled) {
  border-color: rgba(255, 255, 255, 0.32);
  background: rgba(255, 255, 255, 0.09);
}

.toggle.on {
  border-color: var(--accent-border);
  background: rgba(95, 210, 251, 0.2);
  box-shadow: 0 0 12px rgba(95, 210, 251, 0.16);
}

.toggle.on:hover:not(:disabled) {
  border-color: var(--accent);
  background: rgba(95, 210, 251, 0.26);
}

.toggle:disabled {
  opacity: 0.42;
  cursor: default;
}

.knob {
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: #8ea0ab;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.35);
  transition: transform 0.18s cubic-bezier(0.3, 0.7, 0.4, 1), background 0.18s ease, box-shadow 0.18s ease;
}

.toggle.on .knob {
  transform: translateX(16px);
  background: var(--accent-bright);
  box-shadow: 0 0 8px rgba(95, 210, 251, 0.55);
}
</style>
