import type { LightDTO, PatchDTO } from '../bindings/wisp'

export const kelvin = (mirek: number) => (mirek > 0 ? Math.round(1e6 / mirek) : 0)
export const toMirek = (value: number) => Math.round(1e6 / value)
export const clampedKelvin = (mirek: number, min: number, max: number) =>
  Math.min(max, Math.max(min, kelvin(mirek)))

export const pct = (value: number, min: number, max: number) =>
  max > min ? Math.min(100, Math.max(0, ((value - min) / (max - min)) * 100)) : 0

export function hexToRgb(hex: string) {
  const value = hex.replace('#', '')
  return {
    R: parseInt(value.slice(0, 2), 16),
    G: parseInt(value.slice(2, 4), 16),
    B: parseInt(value.slice(4, 6), 16),
  }
}

export function emptyPatch(): PatchDTO {
  return {
    HasOn: false,
    On: false,
    HasBrightness: false,
    Brightness: 0,
    HasMirek: false,
    Mirek: 0,
    HasRGB: false,
    R: 0,
    G: 0,
    B: 0,
  }
}

// The room control uses the range supported by every temperature-capable light.
export function kelvinRange(lights: LightDTO[]) {
  let minK = 0
  let maxK = 0
  for (const light of lights) {
    if (!light.SupportsTemp || light.MirekMin <= 0 || light.MirekMax <= 0) continue
    const lightMin = Math.round(1e6 / light.MirekMax)
    const lightMax = Math.round(1e6 / light.MirekMin)
    minK = minK === 0 ? lightMin : Math.max(minK, lightMin)
    maxK = maxK === 0 ? lightMax : Math.min(maxK, lightMax)
  }
  if (minK === 0 || maxK === 0 || minK > maxK) return { minK: 2200, maxK: 6500 }
  return { minK, maxK }
}
