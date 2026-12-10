<script setup lang="ts">
import { ref, onMounted, computed } from 'vue'
import { WispService } from '../bindings/wisp'

const state = ref<any>(null)
const bridges = ref<any[]>([])
const presets = ref<any[]>([])
const busy = ref('')
const error = ref('')
const selectedId = ref<string>('')
const startupOn = ref(false)
const appVersion = ref('')
const logPath = ref('')

const lightsById = computed(() => {
  const m = new Map<string, any>()
  for (const l of state.value?.Lights ?? []) m.set(l.ID, l)
  return m
})

const roomLights = (room: any) =>
  (room.LightIDs ?? []).map((id: string) => lightsById.value.get(id)).filter(Boolean)

const ungrouped = computed(() => {
  if (!state.value) return []
  const grouped = new Set<string>()
  for (const r of state.value.Rooms ?? []) for (const id of r.LightIDs ?? []) grouped.add(id)
  return (state.value.Lights ?? []).filter((l: any) => !grouped.has(l.ID))
})

const selectedRoom = computed(() => {
  const rooms = state.value?.Rooms ?? []
  if (!rooms.length) return null
  return (
    rooms.find((r: any) => r.ID === selectedId.value) ??
    rooms.find((r: any) => r.IsDefault) ??
    rooms[0]
  )
})

// Kelvin bounds for a target: from the mirek schema of its lights.
function kelvinRange(lights: any[]) {
  let minMirek = Infinity
  let maxMirek = 0
  for (const l of lights) {
    if (l.MirekMin > 0) minMirek = Math.min(minMirek, l.MirekMin)
    if (l.MirekMax > 0) maxMirek = Math.max(maxMirek, l.MirekMax)
  }
  if (!maxMirek) return { minK: 2200, maxK: 6500 }
  return { minK: Math.round(1e6 / maxMirek), maxK: Math.round(1e6 / minMirek) }
}

const roomKelvinRange = computed(() => {
  const r = selectedRoom.value
  return r ? kelvinRange(roomLights(r)) : { minK: 2200, maxK: 6500 }
})

const kelvin = (mirek: number) => (mirek > 0 ? Math.round(1e6 / mirek) : 0)
const toMirek = (k: number) => Math.round(1e6 / k)

function hexToRgb(hex: string) {
  const h = hex.replace('#', '')
  return {
    R: parseInt(h.slice(0, 2), 16),
    G: parseInt(h.slice(2, 4), 16),
    B: parseInt(h.slice(4, 6), 16),
  }
}

async function load() {
  state.value = await WispService.GetState()
}

async function act(fn: () => Promise<any>) {
  error.value = ''
  try {
    const r: any = await fn()
    if (r && r.Success === false) error.value = r.Error || 'Action failed'
  } catch (e) {
    error.value = String(e)
  }
  await load()
}

const patchRoom = (p: any) => act(() => WispService.SetRoom(selectedRoom.value.ID, p))
const patchLight = (id: string, p: any) => act(() => WispService.SetLight(id, p))
const patchRoomRGB = (hex: string) =>
  patchRoom({ HasRGB: true, ...hexToRgb(hex) })
const patchLightRGB = (id: string, hex: string) =>
  patchLight(id, { HasRGB: true, ...hexToRgb(hex) })

async function discover() {
  error.value = ''
  busy.value = 'Searching the local network for Hue Bridges…'
  try {
    bridges.value = (await WispService.Discover()) ?? []
    busy.value = bridges.value.length === 0
      ? 'No bridges found. Are you on the same network as your Bridge?'
      : ''
  } catch (e) {
    busy.value = ''
    error.value = String(e)
  }
}

async function pair(b: any) {
  error.value = ''
  busy.value = `Waiting… press the link button on “${b.Name}” now (about 30 seconds).`
  try {
    const result: any = await WispService.Pair(b.Host || b.IP, b.BridgeID)
    busy.value = ''
    if (result.Success) {
      bridges.value = []
      await load()
    } else {
      error.value = result.Error || 'Pairing failed — try again.'
    }
  } catch (e) {
    busy.value = ''
    error.value = String(e)
  }
}

async function forget() {
  await WispService.Forget()
  bridges.value = []
  selectedId.value = ''
  await load()
}

async function toggleStartup(e: Event) {
  const on = (e.target as HTMLInputElement).checked
  await act(() => WispService.SetStartupEnabled(on))
  startupOn.value = await WispService.StartupEnabled()
}

onMounted(async () => {
  presets.value = (await WispService.ColourPresets()) ?? []
  startupOn.value = await WispService.StartupEnabled()
  appVersion.value = await WispService.AppVersion()
  logPath.value = await WispService.LogPath()
  await load()
  // Keep the window in sync with hub state (hub itself updates via SSE).
  setInterval(() => {
    if (state.value?.Paired) load()
  }, 5000)
})
</script>

<template>
  <main class="poc">
    <header class="head">
      <div class="orb" aria-hidden="true"></div>
      <div>
        <h1>Wisp</h1>
        <p class="tag">Philips Hue tray control</p>
      </div>
    </header>

    <p v-if="!state" class="dim">Loading…</p>

    <!-- Setup / pairing -->
    <section v-else-if="!state.Paired" class="panel">
      <h2>Set up your Bridge</h2>
      <p class="dim">
        Wisp talks directly to your Hue Bridge on the local network — no account, no cloud.
        Discover it below, then press the link button on the Bridge to pair.
      </p>
      <button @click="discover" :disabled="!!busy">Discover bridges</button>
      <p v-if="busy" class="dim">{{ busy }}</p>
      <ul class="bridges" v-if="bridges.length">
        <li v-for="b in bridges" :key="b.BridgeID || b.IP">
          <div>
            <b>{{ b.Name }}</b>
            <span class="dim">{{ b.IP || b.Host }} · {{ b.ModelID }}</span>
          </div>
          <button @click="pair(b)" :disabled="!!busy">Pair</button>
        </li>
      </ul>
    </section>

    <!-- Paired: room rail + controls -->
    <section v-else class="layout">
      <aside class="rail">
        <div class="bridge-line">
          <div>
            <h2>{{ state.Bridge?.ProductName || 'Hue Bridge' }}</h2>
            <span class="dim small">{{ state.Bridge?.Host }}</span>
          </div>
        </div>
        <p v-if="state.Error" class="error small">{{ state.Error }}</p>
        <p v-if="error" class="error small">{{ error }}</p>

        <button
          v-for="room in state.Rooms"
          :key="room.ID"
          class="room-btn"
          :class="{ active: selectedRoom && room.ID === selectedRoom.ID }"
          @click="selectedId = room.ID"
        >
          <span class="dot" :class="{ on: room.On }"></span>
          <span class="room-name">{{ room.Name }}</span>
          <span v-if="room.IsFavourite">★</span>
          <span v-if="room.IsDefault" class="chip">default</span>
        </button>

        <div class="rail-actions">
          <button class="ghost" @click="act(() => WispService.SetAll(true))">All on</button>
          <button class="ghost" @click="act(() => WispService.SetAll(false))">All off</button>
          <button class="ghost" @click="forget">Forget bridge</button>
        </div>

        <div class="prefs">
          <h3>Preferences</h3>
          <label class="check">
            <input type="checkbox" :checked="startupOn" @change="toggleStartup" />
            Start on login
          </label>
          <p class="dim small">
            Wisp {{ appVersion }} · {{ state.Connected ? 'Connected' : 'Reconnecting…' }}
          </p>
          <p class="dim small break" v-if="logPath">Log: {{ logPath }}</p>
        </div>
      </aside>

      <div class="pane" v-if="selectedRoom">
        <div class="pane-head">
          <h2>{{ selectedRoom.Name }}</h2>
          <button @click="act(() => WispService.ToggleRoom(selectedRoom.ID))">
            Turn {{ selectedRoom.On ? 'off' : 'on' }}
          </button>
        </div>
        <div class="row-btns">
          <button class="ghost" @click="act(async () => { await WispService.ToggleFavourite(selectedRoom.ID); return { Success: true } })">
            {{ selectedRoom.IsFavourite ? '★ Favourite' : '☆ Favourite' }}
          </button>
          <button class="ghost" :disabled="selectedRoom.IsDefault"
            @click="act(async () => { await WispService.SetDefaultRoom(selectedRoom.ID); return { Success: true } })">
            {{ selectedRoom.IsDefault ? 'Default room' : 'Set as default' }}
          </button>
        </div>

        <label class="ctl" v-if="selectedRoom.SupportsDimming">
          <span>Brightness <b>{{ Math.round(selectedRoom.Brightness) }}%</b></span>
          <input type="range" min="1" max="100" step="1" :value="Math.round(selectedRoom.Brightness)"
            @change="patchRoom({ HasBrightness: true, Brightness: Number(($event.target as HTMLInputElement).value) })" />
        </label>

        <label class="ctl" v-if="selectedRoom.SupportsTemp && selectedRoom.HasTemp">
          <span>Colour temperature <b>{{ kelvin(selectedRoom.Mirek) }}K</b></span>
          <input type="range" :min="roomKelvinRange.minK" :max="roomKelvinRange.maxK" step="50"
            :value="kelvin(selectedRoom.Mirek)"
            @change="patchRoom({ HasMirek: true, Mirek: toMirek(Number(($event.target as HTMLInputElement).value)) })" />
        </label>

        <div class="ctl" v-if="selectedRoom.SupportsColor">
          <span>Colour</span>
          <div class="swatches">
            <button v-for="p in presets" :key="p.Hex" class="swatch" :style="{ background: p.Hex }"
              :title="p.Name" @click="patchRoomRGB(p.Hex)"></button>
            <input type="color" :value="selectedRoom.ColorHex || '#FFD9A3'"
              @change="patchRoomRGB(($event.target as HTMLInputElement).value)" />
          </div>
        </div>

        <h3>Lights</h3>
        <div v-for="l in roomLights(selectedRoom)" :key="l.ID" class="light-card">
          <div class="light-head">
            <span class="dot" :class="{ on: l.On }"></span>
            <span class="lname">{{ l.Name }}</span>
            <button class="mini" @click="patchLight(l.ID, { HasOn: true, On: !l.On })">
              {{ l.On ? 'Off' : 'On' }}
            </button>
          </div>
          <label class="ctl small-ctl" v-if="l.SupportsDimming">
            <span>Brightness {{ Math.round(l.Brightness) }}%</span>
            <input type="range" min="1" max="100" :value="Math.round(l.Brightness)"
              @change="patchLight(l.ID, { HasBrightness: true, Brightness: Number(($event.target as HTMLInputElement).value) })" />
          </label>
          <label class="ctl small-ctl" v-if="l.SupportsTemp && l.HasTemp && l.Mirek > 0">
            <span>Temp {{ kelvin(l.Mirek) }}K</span>
            <input type="range" :min="kelvinRange([l]).minK" :max="kelvinRange([l]).maxK" step="50"
              :value="kelvin(l.Mirek)"
              @change="patchLight(l.ID, { HasMirek: true, Mirek: toMirek(Number(($event.target as HTMLInputElement).value)) })" />
          </label>
          <div class="ctl small-ctl" v-if="l.SupportsColor">
            <span>Colour</span>
            <input type="color" :value="l.ColorHex || '#FFD9A3'"
              @change="patchLightRGB(l.ID, ($event.target as HTMLInputElement).value)" />
          </div>
        </div>
        <p v-if="roomLights(selectedRoom).length === 0" class="dim">No lights in this room.</p>

        <template v-if="ungrouped.length">
          <h3>Ungrouped lights</h3>
          <ul class="lights">
            <li v-for="l in ungrouped" :key="l.ID">
              <span class="dot" :class="{ on: l.On }"></span>
              <span class="lname">{{ l.Name }}</span>
              <button class="mini" @click="patchLight(l.ID, { HasOn: true, On: !l.On })">
                {{ l.On ? 'Off' : 'On' }}
              </button>
            </li>
          </ul>
        </template>
      </div>
    </section>
  </main>
</template>

<style>
.poc {
  min-height: 100vh;
  padding: 1.6rem 2rem;
  background:
    radial-gradient(560px 360px at 18% 0%, rgba(255, 190, 110, 0.12), transparent 70%),
    #0a0c12;
  color: #e8eaf0;
  font-family: system-ui, sans-serif;
}
.head { display: flex; align-items: center; gap: 1rem; margin-bottom: 1.2rem; }
.orb {
  width: 46px; height: 46px; border-radius: 50%; flex: none;
  background: radial-gradient(circle at 42% 38%, #fff6e8, #ffbe6e 55%, rgba(255, 170, 80, 0.25) 75%, transparent 78%);
  filter: drop-shadow(0 0 18px rgba(255, 180, 90, 0.6));
}
h1 { font-size: 1.8rem; margin: 0; }
h2 { margin: 0 0 0.4rem; font-size: 1.25rem; }
h3 { margin: 1.4rem 0 0.4rem; font-size: 1.05rem; }
.tag { opacity: 0.65; margin: 0.15rem 0 0; }
.dim { opacity: 0.65; font-size: 0.92rem; }
.small { font-size: 0.82rem; }
.error { color: #ff9d8a; }
.panel { max-width: 34rem; }
button {
  padding: 0.42rem 1rem; border-radius: 999px;
  border: 1px solid rgba(255, 190, 110, 0.5);
  background: transparent; color: #ffcf99; cursor: pointer; font: inherit;
}
button:hover:not(:disabled) { background: rgba(255, 190, 110, 0.12); }
button:disabled { opacity: 0.45; cursor: default; }
button.ghost { border-color: rgba(255, 255, 255, 0.25); color: #c8ccd6; font-size: 0.85rem; }
button.mini { padding: 0.18rem 0.7rem; font-size: 0.82rem; }
.bridges, .lights { list-style: none; padding: 0; margin: 0.8rem 0 0; }
.bridges li {
  display: flex; justify-content: space-between; align-items: center; gap: 1rem;
  padding: 0.7rem 0.9rem; margin-bottom: 0.5rem;
  border: 1px solid rgba(255, 255, 255, 0.12); border-radius: 12px;
  background: rgba(255, 255, 255, 0.03); font-size: 0.95rem;
}
.bridges li span { display: block; margin-top: 0.15rem; }
.layout { display: flex; gap: 1.6rem; align-items: flex-start; }
.rail { width: 230px; flex: none; display: flex; flex-direction: column; gap: 0.4rem; }
.bridge-line { margin-bottom: 0.4rem; }
.room-btn {
  display: flex; align-items: center; gap: 0.55rem; width: 100%;
  padding: 0.5rem 0.8rem; border-radius: 10px; text-align: left;
  border: 1px solid transparent; color: #e8eaf0; background: transparent;
}
.room-btn:hover { background: rgba(255, 255, 255, 0.05); }
.room-btn.active { border-color: rgba(255, 190, 110, 0.45); background: rgba(255, 190, 110, 0.08); }
.room-name { flex: 1; }
.chip {
  font-size: 0.68rem; padding: 0.08rem 0.45rem; border-radius: 999px;
  border: 1px solid rgba(255, 190, 110, 0.5); color: #ffcf99;
}
.rail-actions { display: flex; flex-wrap: wrap; gap: 0.4rem; margin-top: 0.8rem; }
.prefs { margin-top: 1.2rem; border-top: 1px solid rgba(255, 255, 255, 0.1); padding-top: 0.8rem; }
.check { display: flex; align-items: center; gap: 0.5rem; cursor: pointer; margin-bottom: 0.4rem; }
.check input { accent-color: #ffbe6e; width: 16px; height: 16px; }
.break { word-break: break-all; }
.pane {
  flex: 1; min-width: 0; max-width: 560px;
  max-height: calc(100vh - 150px); overflow-y: auto; padding-right: 0.6rem;
}
.pane-head { display: flex; justify-content: space-between; align-items: center; }
.row-btns { display: flex; gap: 0.4rem; margin: 0.4rem 0 0.8rem; }
.ctl { display: block; margin: 0.9rem 0; }
.ctl span { display: block; margin-bottom: 0.3rem; opacity: 0.85; }
.ctl input[type='range'] { width: 100%; accent-color: #ffbe6e; }
.small-ctl { margin: 0.5rem 0; }
.swatches { display: flex; align-items: center; gap: 0.45rem; flex-wrap: wrap; }
.swatch {
  width: 30px; height: 30px; border-radius: 50%; padding: 0;
  border: 2px solid rgba(255, 255, 255, 0.35);
}
.swatch:hover { transform: scale(1.12); }
.light-card {
  border: 1px solid rgba(255, 255, 255, 0.1); border-radius: 12px;
  padding: 0.7rem 0.9rem; margin-bottom: 0.6rem; background: rgba(255, 255, 255, 0.02);
}
.light-head { display: flex; align-items: center; gap: 0.6rem; }
.lights li { display: flex; align-items: center; gap: 0.6rem; padding: 0.3rem 0; }
.dot { width: 10px; height: 10px; border-radius: 50%; flex: none; background: #4a4f5c; }
.dot.on { background: #ffbe6e; box-shadow: 0 0 10px rgba(255, 190, 110, 0.8); }
.lname { flex: 1; min-width: 6rem; }
input[type='color'] {
  width: 44px; height: 30px; padding: 0; border: 1px solid rgba(255,255,255,0.3);
  border-radius: 8px; background: transparent; cursor: pointer;
}
</style>
