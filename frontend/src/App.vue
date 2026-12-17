<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  WispService,
  type ActionResultDTO,
  type ColourPresetDTO,
  type DiscoveredDTO,
  type LightDTO,
  type PatchDTO,
  type RoomDTO,
  type StateDTO,
  type UpdateStatusDTO,
} from '../bindings/wisp'
import WispMark from './components/WispMark.vue'
import LightCard from './components/LightCard.vue'
import { clampedKelvin, emptyPatch, hexToRgb, kelvin, kelvinRange, pct, toMirek } from './hue'

const state = ref<StateDTO | null>(null)
const bridges = ref<DiscoveredDTO[]>([])
const presets = ref<ColourPresetDTO[]>([])
const pending = ref(0)
const discovering = ref(false)
const pairing = ref(false)
const forgetting = ref(false)
const initialising = ref(false)
const confirmForget = ref(false)
const setupStatus = ref('')
const error = ref('')
const selectedId = ref('')
const startupOn = ref(false)
const appVersion = ref('')
const logPath = ref('')
const updateChannel = ref('stable')
const updateMessage = ref('')
const updateAvailable = ref('')
const updateReady = ref(false)
const updating = ref(false)

let loadSequence = 0
let pollTimer: number | undefined

const lightsById = computed(() => {
  const byID = new Map<string, LightDTO>()
  for (const light of state.value?.Lights ?? []) byID.set(light.ID, light)
  return byID
})

const roomLights = (room: RoomDTO | null): LightDTO[] =>
  room ? (room.LightIDs ?? []).map((id) => lightsById.value.get(id)).filter((light): light is LightDTO => !!light) : []

const ungrouped = computed(() => {
  const grouped = new Set<string>()
  for (const room of state.value?.Rooms ?? []) for (const id of room.LightIDs ?? []) grouped.add(id)
  return (state.value?.Lights ?? []).filter((light) => !grouped.has(light.ID))
})

const sortedRooms = computed(() => {
  const rooms = [...(state.value?.Rooms ?? [])]
  return rooms.sort((a, b) => Number(b.IsFavourite) - Number(a.IsFavourite) || a.Name.localeCompare(b.Name))
})

const selectedRoom = computed<RoomDTO | null>(() => {
  const rooms = state.value?.Rooms ?? []
  if (!rooms.length) return null
  return rooms.find((room) => room.ID === selectedId.value) ?? rooms.find((room) => room.IsDefault) ?? rooms[0]
})

const roomKelvinRange = computed(() => kelvinRange(roomLights(selectedRoom.value)))
const controlsDisabled = computed(() => !state.value?.Connected || pending.value > 0 || forgetting.value)
const setupBusy = computed(() => discovering.value || pairing.value)
const connectionLabel = computed(() => {
  if (state.value?.Connected) return 'Connected'
  if (state.value?.WaitingForKey) return 'Waiting for keychain'
  return state.value?.Error ? 'Disconnected' : 'Reconnecting…'
})

function errorMessage(reason: unknown, fallback: string) {
  if (reason instanceof Error && reason.message) return reason.message
  if (typeof reason === 'string' && reason) return reason
  return fallback
}

async function load(silent = false) {
  const request = ++loadSequence
  try {
    const next = await WispService.GetState()
    if (request === loadSequence) state.value = next
    return true
  } catch (reason) {
    if (!silent && request === loadSequence) {
      error.value = errorMessage(reason, 'Could not load the current Bridge state.')
    }
    return false
  }
}

async function act(fn: () => Promise<ActionResultDTO>) {
  pending.value += 1
  error.value = ''
  try {
    const result = await fn()
    if (!result.Success) error.value = result.Error || 'The action failed.'
  } catch (reason) {
    error.value = errorMessage(reason, 'The action failed.')
  } finally {
    await load()
    pending.value -= 1
  }
}

function toggleSelectedRoom() {
  const room = selectedRoom.value
  if (room) return act(() => WispService.ToggleRoom(room.ID))
}

function toggleSelectedFavourite() {
  const room = selectedRoom.value
  if (room) return act(() => WispService.ToggleFavourite(room.ID))
}

function setSelectedDefault() {
  const room = selectedRoom.value
  if (room) return act(() => WispService.SetDefaultRoom(room.ID))
}

function patchRoom(patch: Partial<PatchDTO>) {
  const room = selectedRoom.value
  if (room) return act(() => WispService.SetRoom(room.ID, { ...emptyPatch(), ...patch }))
}

function patchLight(lightID: string, patch: Partial<PatchDTO>) {
  return act(() => WispService.SetLight(lightID, { ...emptyPatch(), ...patch }))
}

function toggleLight(lightID: string) {
  return act(async () => {
    const light = lightsById.value.get(lightID)
    return WispService.SetLight(lightID, { ...emptyPatch(), HasOn: true, On: !light?.On })
  })
}

function patchRoomRGB(hex: string) {
  return patchRoom({ HasRGB: true, ...hexToRgb(hex) })
}

async function discover() {
  if (setupBusy.value) return
  error.value = ''
  discovering.value = true
  setupStatus.value = 'Searching the local network for Hue Bridges…'
  try {
    const result = await WispService.Discover()
    if (result.Error) throw new Error(result.Error)
    bridges.value = result.Bridges ?? []
    setupStatus.value = bridges.value.length === 0
      ? 'No bridges found. Check that Wisp and your Bridge are on the same network, then try again.'
      : ''
  } catch (reason) {
    setupStatus.value = ''
    error.value = errorMessage(reason, 'Bridge discovery failed. Please try again.')
  } finally {
    discovering.value = false
  }
}

async function pair(bridge: DiscoveredDTO) {
  if (setupBusy.value) return
  error.value = ''
  pairing.value = true
  setupStatus.value = `Waiting… press the link button on “${bridge.Name}” now (about 35 seconds).`
  try {
    const result = await WispService.Pair(bridge.Host || bridge.IP, bridge.BridgeID)
    setupStatus.value = ''
    if (!result.Success) {
      error.value = result.Error || 'Pairing failed — try again.'
      await load()
      return
    }
    bridges.value = []
    await load()
  } catch (reason) {
    setupStatus.value = ''
    error.value = errorMessage(reason, 'Pairing failed — try again.')
  } finally {
    pairing.value = false
  }
}

async function forget() {
  if (forgetting.value) return
  forgetting.value = true
  error.value = ''
  try {
    const result = await WispService.Forget()
    if (!result.Success) {
      error.value = result.Error || 'Could not forget the Bridge.'
      return
    }
    bridges.value = []
    selectedId.value = ''
    confirmForget.value = false
    state.value = { Paired: false, WaitingForKey: false, Connected: false, Bridge: null, Rooms: [], Lights: [], Error: '' }
    await load()
  } catch (reason) {
    error.value = errorMessage(reason, 'Could not forget the Bridge.')
  } finally {
    forgetting.value = false
  }
}

async function toggleStartup(event: Event) {
  const input = event.target as HTMLInputElement
  const on = input.checked
  // Track the DOM state so a failed save can visibly snap back.
  startupOn.value = on
  await act(() => WispService.SetStartupEnabled(on))
  try {
    const actual = await WispService.StartupEnabled()
    startupOn.value = actual
    input.checked = actual
  } catch (reason) {
    error.value = errorMessage(reason, 'Could not read the start-on-login setting.')
  }
}

function applyUpdateStatus(status: UpdateStatusDTO) {
  updateChannel.value = status.Channel === 'unstable' ? 'unstable' : 'stable'
  updateReady.value = status.State === 'ready'
  updateAvailable.value = updateReady.value ? '' : (status.Available ? status.Version : '')
  if (status.Error) updateMessage.value = status.Error
  else if (updateReady.value) updateMessage.value = 'Update downloaded. Finish the update to continue.'
  else if (status.Available) updateMessage.value = `Version ${status.Version} is available.`
  else if (status.State === 'up-to-date') updateMessage.value = 'Wisp is up to date.'
  else updateMessage.value = ''
}

async function changeUpdateChannel(event: Event) {
  const select = event.target as HTMLSelectElement
  const channel = select.value
  const previous = updateChannel.value
  updateChannel.value = channel
  updating.value = true
  const fail = (message: string) => {
    updateChannel.value = previous
    select.value = previous
    updateMessage.value = message
  }
  try {
    const result = await WispService.SetUpdateChannel(channel)
    if (!result.Success) {
      fail(result.Error || 'Could not change the update channel.')
      return
    }
    updateAvailable.value = ''
    updateReady.value = false
    updateMessage.value = ''
  } catch (reason) {
    fail(errorMessage(reason, 'Could not change the update channel.'))
  } finally {
    updating.value = false
  }
}

async function checkForUpdate(silent = false) {
  if (updating.value) return
  updating.value = true
  if (!silent) updateMessage.value = 'Checking for updates…'
  try {
    const status = await WispService.CheckForUpdate()
    if (!silent || !status.Error) applyUpdateStatus(status)
  } catch (reason) {
    if (!silent) updateMessage.value = errorMessage(reason, 'Could not check for updates.')
  } finally {
    updating.value = false
  }
}

async function installUpdate() {
  if (updating.value) return
  updating.value = true
  updateMessage.value = 'Downloading and verifying the update…'
  try {
    const result = await WispService.InstallUpdate()
    if (!result.Success) {
      updateMessage.value = result.Error || 'The update could not be installed.'
      return
    }
    updateAvailable.value = ''
    updateReady.value = true
    updateMessage.value = 'Update downloaded. Finish the update to continue.'
  } catch (reason) {
    updateMessage.value = errorMessage(reason, 'The update could not be installed.')
  } finally {
    updating.value = false
  }
}

async function restartForUpdate() {
  updating.value = true
  try {
    const result = await WispService.RestartForUpdate()
    if (!result.Success) updateMessage.value = result.Error || 'Could not restart Wisp.'
  } catch (reason) {
    updateMessage.value = errorMessage(reason, 'Could not restart Wisp.')
  } finally {
    updating.value = false
  }
}

async function initialise() {
  if (initialising.value) return
  initialising.value = true
  error.value = ''
  const [stateResult, presetsResult, startupResult, versionResult, logResult, updateResult] = await Promise.allSettled([
    load(),
    WispService.ColourPresets(),
    WispService.StartupEnabled(),
    WispService.AppVersion(),
    WispService.LogPath(),
    WispService.UpdateStatus(),
  ])

  if (stateResult.status === 'fulfilled' && !stateResult.value && !error.value) {
    error.value = 'Could not load the current Bridge state.'
  }
  if (presetsResult.status === 'fulfilled') presets.value = presetsResult.value ?? []
  if (startupResult.status === 'fulfilled') startupOn.value = startupResult.value
  if (versionResult.status === 'fulfilled') appVersion.value = versionResult.value
  if (logResult.status === 'fulfilled') logPath.value = logResult.value
  if (updateResult.status === 'fulfilled') applyUpdateStatus(updateResult.value)

  const failure = [presetsResult, startupResult, versionResult, logResult].find((result) => result.status === 'rejected')
  if (failure?.status === 'rejected' && !error.value) {
    error.value = errorMessage(failure.reason, 'Some preferences could not be loaded.')
  }
  initialising.value = false
  void checkForUpdate(true)
}

function swatchSelected(hex: string) {
  return selectedRoom.value?.ColorHex?.toLowerCase() === hex.toLowerCase()
}

onMounted(() => {
  void initialise()
  pollTimer = window.setInterval(() => {
    // Do not race a command that is already in flight: its own reload runs
    // after the Bridge confirms the change, and an older poll response could
    // briefly put the previous state back on screen.
    if (state.value?.Paired && pending.value === 0 && !forgetting.value) void load(true)
  }, 5000)
})

onBeforeUnmount(() => {
  if (pollTimer !== undefined) window.clearInterval(pollTimer)
})
</script>

<template>
  <main class="app" :aria-busy="initialising || pending > 0">
    <header class="head">
      <WispMark class="mark" />
      <div>
        <h1>Wisp</h1>
        <p class="tag">Philips Hue tray control</p>
      </div>
    </header>

    <p v-if="!state && initialising" class="loading" role="status">
      <span class="spinner" aria-hidden="true"></span>
      Loading…
    </p>

    <section v-else-if="!state" class="panel startup-error" role="alert">
      <h2>Couldn’t start Wisp</h2>
      <p class="dim">{{ error || 'The Bridge state could not be loaded.' }}</p>
      <button class="primary" @click="initialise">Try again</button>
    </section>

    <section v-else-if="!state.Paired" class="panel setup-panel">
      <div class="setup-copy">
        <h2>Set up your Bridge</h2>
        <p class="dim">
          Wisp talks directly to your Hue Bridge on the local network — no account, no cloud.
          Discover it below, then press the link button on the Bridge to pair.
        </p>
      </div>

      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="primary" :disabled="setupBusy" @click="discover">
        {{ discovering ? 'Discovering…' : 'Discover bridges' }}
      </button>
      <p v-if="setupStatus" class="setup-status" role="status">{{ setupStatus }}</p>

      <ul v-if="bridges.length" class="bridges">
        <li v-for="bridge in bridges" :key="bridge.BridgeID || bridge.IP">
          <div>
            <b>{{ bridge.Name }}</b>
            <span class="dim">{{ bridge.IP || bridge.Host }} · {{ bridge.ModelID }}</span>
          </div>
          <button :disabled="setupBusy" @click="pair(bridge)">Pair</button>
        </li>
      </ul>
    </section>

    <section v-else class="layout">
      <aside class="rail">
        <div class="bridge-line">
          <h2>{{ state.Bridge?.ProductName || 'Hue Bridge' }}</h2>
          <span class="dim small host">{{ state.Bridge?.Host }}</span>
          <span class="status" :class="{ off: !state.Connected }" role="status">
            <span class="status-dot" aria-hidden="true"></span>{{ connectionLabel }}
          </span>
        </div>

        <p v-if="state.Error" class="error small connection-error">
          Wisp will keep trying to reconnect. {{ state.Error }}
        </p>
        <p v-if="error" class="error small" role="alert">{{ error }}</p>

        <nav v-if="sortedRooms.length" class="rooms" aria-label="Rooms">
          <button
            v-for="room in sortedRooms"
            :key="room.ID"
            class="room-btn"
            :class="{ active: selectedRoom && room.ID === selectedRoom.ID }"
            @click="selectedId = room.ID"
          >
            <span class="dot" :class="{ on: room.On }" aria-hidden="true"></span>
            <span class="room-name">{{ room.Name }}</span>
            <span class="room-state">{{ room.On ? 'on' : 'off' }}</span>
            <span v-if="room.IsFavourite" aria-hidden="true">★</span>
            <span v-if="room.IsDefault" class="chip">default</span>
          </button>
        </nav>
        <p v-else-if="state.WaitingForKey" class="dim small">Waiting for the saved Bridge key…</p>
        <p v-else class="dim small">No rooms found on this Bridge.</p>

        <div class="rail-actions">
          <button class="ghost" :disabled="controlsDisabled" @click="act(() => WispService.SetAll(true))">All on</button>
          <button class="ghost" :disabled="controlsDisabled" @click="act(() => WispService.SetAll(false))">All off</button>
          <button class="ghost danger" :disabled="forgetting || pending > 0" @click="confirmForget = true">Forget bridge</button>
        </div>

        <div v-if="confirmForget" class="confirm" role="alertdialog" aria-labelledby="forget-title">
          <p id="forget-title">Forget this Bridge? Its pairing and room preferences will be removed.</p>
          <div class="row-btns">
            <button class="danger-solid" :disabled="forgetting || pending > 0" @click="forget">
              {{ forgetting ? 'Forgetting…' : 'Forget bridge' }}
            </button>
            <button class="ghost" :disabled="forgetting" @click="confirmForget = false">Cancel</button>
          </div>
        </div>

        <div class="prefs">
          <h3>Preferences</h3>
          <label class="check">
            <input type="checkbox" :checked="startupOn" :disabled="pending > 0" @change="toggleStartup" />
            Start on login
          </label>
          <p v-if="appVersion" class="dim small">Wisp {{ appVersion }}</p>

          <div class="update">
            <label class="check">
              <span>Update channel</span>
              <select :value="updateChannel" :disabled="updating || updateReady" @change="changeUpdateChannel">
                <option value="stable">Stable</option>
                <option value="unstable">Unstable</option>
              </select>
            </label>
            <p v-if="updateMessage" class="dim small">{{ updateMessage }}</p>
            <div class="row-btns">
              <button class="ghost" :disabled="updating" @click="checkForUpdate(false)">Check for updates</button>
              <button v-if="updateAvailable" class="primary" :disabled="updating" @click="installUpdate">
                Update to {{ updateAvailable }}
              </button>
              <button v-if="updateReady" class="primary" :disabled="updating" @click="restartForUpdate">
                Finish update
              </button>
            </div>
          </div>

          <p v-if="logPath" class="dim small logline" tabindex="0">{{ logPath }}</p>
        </div>
      </aside>

      <div class="pane">
        <template v-if="selectedRoom">
          <div class="pane-head">
            <h2>{{ selectedRoom.Name }}</h2>
            <button class="primary" :disabled="controlsDisabled" @click="toggleSelectedRoom">
              Turn {{ selectedRoom.On ? 'off' : 'on' }}
            </button>
          </div>
          <div class="row-btns">
            <button class="ghost" :disabled="pending > 0" @click="toggleSelectedFavourite">
              {{ selectedRoom.IsFavourite ? '★ Favourite' : '☆ Favourite' }}
            </button>
            <button class="ghost" :disabled="selectedRoom.IsDefault || pending > 0" @click="setSelectedDefault">
              {{ selectedRoom.IsDefault ? 'Default room' : 'Set as default' }}
            </button>
          </div>

          <label v-if="selectedRoom.SupportsDimming" class="ctl">
            <span>Brightness <b>{{ Math.round(selectedRoom.Brightness) }}%</b></span>
            <input
              type="range"
              min="1"
              max="100"
              step="1"
              :value="Math.round(selectedRoom.Brightness)"
              :disabled="controlsDisabled"
              :style="{ '--fill': pct(selectedRoom.Brightness, 1, 100) + '%' }"
              @change="patchRoom({ HasBrightness: true, Brightness: Number(($event.target as HTMLInputElement).value) })"
            />
          </label>

          <label v-if="selectedRoom.SupportsTemp && selectedRoom.HasTemp" class="ctl">
            <span>Colour temperature <b>{{ kelvin(selectedRoom.Mirek) }}K</b></span>
            <input
              class="temp-range"
              type="range"
              :min="roomKelvinRange.minK"
              :max="roomKelvinRange.maxK"
              step="1"
              :value="clampedKelvin(selectedRoom.Mirek, roomKelvinRange.minK, roomKelvinRange.maxK)"
              :disabled="controlsDisabled"
              @change="patchRoom({ HasMirek: true, Mirek: toMirek(Number(($event.target as HTMLInputElement).value)) })"
            />
          </label>

          <div v-if="selectedRoom.SupportsColor" class="ctl">
            <span>Colour</span>
            <div class="swatches">
              <button
                v-for="preset in presets"
                :key="preset.Hex"
                class="swatch"
                :class="{ selected: swatchSelected(preset.Hex) }"
                :style="{ background: preset.Hex }"
                :title="preset.Name"
                :aria-label="`${preset.Name} colour`"
                :aria-pressed="swatchSelected(preset.Hex)"
                :disabled="controlsDisabled"
                @click="patchRoomRGB(preset.Hex)"
              ></button>
              <input
                type="color"
                :value="selectedRoom.ColorHex || '#A6F0FF'"
                aria-label="Room colour"
                :disabled="controlsDisabled"
                @change="patchRoomRGB(($event.target as HTMLInputElement).value)"
              />
            </div>
          </div>

          <h3>Lights</h3>
          <div v-if="roomLights(selectedRoom).length" class="lights-grid">
            <LightCard
              v-for="light in roomLights(selectedRoom)"
              :key="light.ID"
              :light="light"
              :disabled="controlsDisabled"
              @patch="patchLight(light.ID, $event)"
              @toggle="toggleLight(light.ID)"
            />
          </div>
          <p v-else class="dim empty-room">No lights in this room.</p>
        </template>

        <section v-else-if="state.WaitingForKey" class="empty-state">
          <h2>Waiting for the Bridge key</h2>
          <p class="dim">{{ state.Error || 'Wisp will connect when the desktop keychain is ready.' }}</p>
        </section>
        <section v-else class="empty-state">
          <h2>No rooms found</h2>
          <p class="dim">Wisp can still control any lights that aren’t assigned to a room.</p>
        </section>

        <section v-if="ungrouped.length" class="ungrouped">
          <h3>Ungrouped lights</h3>
          <div class="lights-grid">
            <LightCard
              v-for="light in ungrouped"
              :key="light.ID"
              :light="light"
              :disabled="controlsDisabled"
              @patch="patchLight(light.ID, $event)"
              @toggle="toggleLight(light.ID)"
            />
          </div>
        </section>
      </div>
    </section>
  </main>
</template>

<style scoped>
.app {
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100vh;
  height: 100dvh;
  min-height: 0;
  overflow: hidden;
  padding: clamp(1rem, 3vh, 1.6rem) clamp(1rem, 3vw, 2.25rem);
  background:
    radial-gradient(560px 360px at 18% 0%, rgba(95, 210, 251, 0.10), transparent 70%),
    var(--ink);
  color: var(--text);
}

.head {
  display: flex;
  flex: none;
  align-items: center;
  gap: 0.9rem;
  min-width: 0;
  margin-bottom: 1.2rem;
}

.mark {
  width: 48px;
  height: 48px;
  flex: none;
  filter: drop-shadow(0 0 16px rgba(95, 210, 251, 0.42));
  animation: orb-breathe 4.5s ease-in-out infinite;
}

h1 {
  margin: 0;
  font-size: 1.8rem;
  line-height: 1.1;
  letter-spacing: -0.03em;
}

h2 {
  margin: 0 0 0.45rem;
  font-size: 1.25rem;
  line-height: 1.25;
}

h3 {
  margin: 1.4rem 0 0.5rem;
  font-size: 0.78rem;
  font-weight: 700;
  letter-spacing: 0.09em;
  text-transform: uppercase;
  color: var(--muted);
}

.tag {
  margin: 0.2rem 0 0;
  color: var(--muted);
  font-size: 0.9rem;
}

.dim {
  color: var(--muted);
  font-size: 0.92rem;
  line-height: 1.55;
}

.small {
  font-size: 0.8rem;
}

.error {
  color: var(--danger);
  font-size: 0.86rem;
  line-height: 1.5;
}

.loading {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  margin: auto;
  color: var(--muted);
}

.spinner {
  width: 18px;
  height: 18px;
  border: 2px solid var(--border-strong);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

.panel {
  width: 100%;
  min-height: 0;
  max-width: 38rem;
  margin: auto;
  overflow-y: auto;
  padding: clamp(1.1rem, 3vw, 1.8rem);
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--panel);
  box-shadow: 0 24px 80px rgba(0, 0, 0, 0.24);
  animation: wisp-enter 0.35s ease both;
}

.setup-copy {
  margin-bottom: 1.2rem;
}

.setup-copy p {
  margin: 0;
}

.setup-panel > .error {
  margin: 0 0 0.9rem;
}

.setup-status {
  margin: 0.9rem 0 0;
  color: var(--muted);
  font-size: 0.88rem;
  line-height: 1.5;
}

.startup-error .primary {
  margin-top: 1rem;
}

button {
  padding: 0.46rem 0.95rem;
  border: 1px solid var(--accent-border);
  border-radius: 999px;
  background: transparent;
  color: var(--accent-bright);
  font-size: 0.88rem;
  font-weight: 600;
  cursor: pointer;
  transition: transform 0.15s ease, background 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}

button:hover:not(:disabled) {
  border-color: var(--accent);
  background: var(--accent-soft);
}

button:active:not(:disabled) {
  transform: scale(0.97);
}

button:disabled {
  opacity: 0.42;
  cursor: default;
}

button.primary {
  border-color: transparent;
  background: linear-gradient(135deg, #a6f0ff, #2f9bee);
  color: #06212e;
  box-shadow: 0 8px 24px rgba(47, 155, 238, 0.2);
}

button.primary:hover:not(:disabled) {
  background: linear-gradient(135deg, #c4f7ff, #5fd2fb);
}

button.ghost {
  border-color: var(--border-strong);
  color: #c3d5de;
  background: transparent;
  font-size: 0.8rem;
  font-weight: 500;
}

button.ghost:hover:not(:disabled) {
  border-color: rgba(255, 255, 255, 0.3);
  background: rgba(255, 255, 255, 0.05);
}

button.danger {
  border-color: rgba(255, 157, 138, 0.3);
  color: var(--danger);
}

button.danger:hover:not(:disabled),
button.danger-solid {
  border-color: var(--danger);
  background: rgba(255, 157, 138, 0.12);
}

button.danger-solid {
  color: #ffe1dc;
}

.bridges,
.ungrouped {
  margin: 1rem 0 0;
  padding: 0;
  list-style: none;
}

.bridges li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  margin-top: 0.55rem;
  padding: 0.8rem 0.9rem;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: rgba(255, 255, 255, 0.025);
}

.bridges li span {
  display: block;
  margin-top: 0.2rem;
}

.layout {
  display: flex;
  flex: 1;
  gap: clamp(1rem, 2.5vw, 1.8rem);
  width: 100%;
  min-height: 0;
  overflow: hidden;
  animation: wisp-enter 0.35s ease both;
}

.rail {
  display: flex;
  flex: 0 1 250px;
  flex-direction: column;
  gap: 0.4rem;
  min-width: 190px;
  max-width: 290px;
  min-height: 0;
  overflow-y: auto;
  padding-right: 0.25rem;
  scrollbar-width: thin;
  scrollbar-color: var(--border-strong) transparent;
}

.bridge-line {
  margin-bottom: 0.45rem;
}

.host {
  display: block;
  overflow-wrap: anywhere;
}

.status {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  margin-top: 0.5rem;
  padding: 0.2rem 0.6rem;
  border: 1px solid rgba(140, 224, 176, 0.35);
  border-radius: 999px;
  background: rgba(140, 224, 176, 0.07);
  color: #baf0d1;
  font-size: 0.75rem;
}

.status.off {
  border-color: rgba(255, 179, 71, 0.4);
  background: rgba(255, 179, 71, 0.07);
  color: #ffd9a3;
}

.status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--success);
  box-shadow: 0 0 8px rgba(140, 224, 176, 0.7);
}

.status.off .status-dot {
  background: var(--warning);
  box-shadow: 0 0 8px rgba(255, 179, 71, 0.7);
}

.connection-error {
  margin: 0.25rem 0;
}

.rooms {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.room-btn {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  width: 100%;
  min-width: 0;
  padding: 0.55rem 0.7rem;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text);
  font-size: 0.88rem;
  font-weight: 500;
  text-align: left;
}

.room-btn:hover:not(:disabled) {
  border-color: var(--border);
  background: rgba(255, 255, 255, 0.04);
}

.room-btn.active {
  border-color: var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent-bright);
}

.room-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.room-state {
  color: var(--muted);
  font-size: 0.72rem;
}

.chip {
  padding: 0.08rem 0.4rem;
  border: 1px solid var(--accent-border);
  border-radius: 999px;
  color: var(--accent-bright);
  font-size: 0.64rem;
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
  box-shadow: 0 0 9px rgba(95, 210, 251, 0.72);
}

.rail-actions,
.row-btns {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.rail-actions {
  margin-top: 0.8rem;
}

.confirm {
  margin-top: 0.65rem;
  padding: 0.75rem;
  border: 1px solid rgba(255, 157, 138, 0.28);
  border-radius: var(--radius-sm);
  background: rgba(255, 157, 138, 0.06);
}

.confirm p {
  margin: 0 0 0.65rem;
  color: #f0c7c0;
  font-size: 0.8rem;
  line-height: 1.45;
}

.prefs {
  margin-top: 1.2rem;
  padding-top: 0.9rem;
  border-top: 1px solid var(--border);
}

.update {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  margin-top: 0.6rem;
}

.update select {
  margin-left: auto;
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  background: var(--panel);
  color: var(--text);
  font: inherit;
  font-size: 0.8rem;
}

.update select:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.check {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: #c3d5de;
  font-size: 0.86rem;
  cursor: pointer;
}

.check input {
  width: 16px;
  height: 16px;
  margin: 0;
  accent-color: var(--accent);
}

.logline {
  margin-bottom: 0;
  overflow-wrap: anywhere;
  line-height: 1.45;
  user-select: text;
  cursor: text;
}

.pane {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  padding-right: 0.6rem;
  scrollbar-width: thin;
  scrollbar-color: var(--border-strong) transparent;
}

.pane-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem 0.75rem;
}

.pane > .row-btns {
  margin: 0.65rem 0 1rem;
}

.ctl {
  display: block;
  margin: 1rem 0;
}

.ctl > span {
  display: flex;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.5rem;
  color: var(--muted);
  font-size: 0.86rem;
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
  background: #eafeff;
  box-shadow: 0 0 10px rgba(95, 210, 251, 0.5);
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
  background: #eafeff;
  box-shadow: 0 0 10px rgba(95, 210, 251, 0.5);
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

.swatches {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.swatch {
  width: 30px;
  height: 30px;
  padding: 0;
  border: 2px solid var(--border-strong);
  border-radius: 50%;
  box-shadow: inset 0 0 0 2px rgba(10, 12, 18, 0.45);
}

.swatch:hover:not(:disabled) {
  border-color: rgba(255, 255, 255, 0.65);
}

.swatch.selected {
  border-color: #eafeff;
  box-shadow: 0 0 0 2px var(--ink), 0 0 0 4px var(--accent);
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

.lights-grid {
  display: grid;
  gap: 0.7rem;
  grid-template-columns: repeat(auto-fill, minmax(min(280px, 100%), 1fr));
}

.empty-room,
.empty-state {
  color: var(--muted);
}

.empty-state {
  padding: 1.25rem;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
}

.empty-state p {
  margin: 0;
}

.ungrouped {
  margin-top: 1.5rem;
}

.pane::-webkit-scrollbar,
.rail::-webkit-scrollbar,
.panel::-webkit-scrollbar {
  width: 10px;
}

.pane::-webkit-scrollbar-thumb,
.rail::-webkit-scrollbar-thumb,
.panel::-webkit-scrollbar-thumb {
  border: 3px solid transparent;
  border-radius: 999px;
  background: var(--border-strong);
  background-clip: content-box;
}

@keyframes wisp-enter {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: none; }
}

@keyframes orb-breathe {
  0%, 100% { transform: scale(1); filter: drop-shadow(0 0 14px rgba(95, 210, 251, 0.38)); }
  50% { transform: scale(1.045); filter: drop-shadow(0 0 22px rgba(95, 210, 251, 0.58)); }
}

@keyframes spin {
  to { transform: rotate(360deg); }
}

@media (max-width: 760px) {
  .layout {
    flex-direction: column;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--border-strong) transparent;
  }

  .rail {
    flex: 0 0 auto;
    width: 100%;
    max-width: none;
    min-width: 0;
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
    overflow: visible;
    padding-right: 0;
  }

  .rail > p,
  .bridge-line,
  .prefs,
  .confirm {
    width: 100%;
  }

  .rooms {
    flex-basis: 100%;
    flex-direction: row;
    flex-wrap: wrap;
  }

  .room-btn {
    width: auto;
    flex: 0 1 auto;
  }

  .rail-actions {
    margin-top: 0.2rem;
  }

  .pane {
    flex: 0 0 auto;
    overflow: visible;
    padding-right: 0;
  }
}

@media (max-width: 480px) {
  .app { padding: 0.9rem; }
  .head { gap: 0.7rem; margin-bottom: 0.8rem; }
  .mark { width: 40px; height: 40px; }
  h1 { font-size: 1.45rem; }
  .tag { font-size: 0.82rem; }
  .pane-head h2 { font-size: 1.1rem; }
  .room-btn { padding: 0.42rem 0.6rem; font-size: 0.84rem; }
  .swatch { width: 28px; height: 28px; }
  button { padding: 0.4rem 0.8rem; }
}

@media (max-height: 560px) {
  .head { margin-bottom: 0.6rem; }
  .mark { width: 36px; height: 36px; }
  h1 { font-size: 1.35rem; }
  .prefs { margin-top: 0.7rem; }
}

@media (min-width: 1200px) {
  .lights-grid { grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); }
}
</style>
