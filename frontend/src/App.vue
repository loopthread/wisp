<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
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
import RangeControl from './components/RangeControl.vue'
import ToggleSwitch from './components/ToggleSwitch.vue'
import { clampedKelvin, emptyPatch, hexToRgb, kelvinRange, toMirek } from './hue'

const state = ref<StateDTO | null>(null)
const bridges = ref<DiscoveredDTO[]>([])
const presets = ref<ColourPresetDTO[]>([])
const pending = ref(0)
const discovering = ref(false)
const pairing = ref(false)
const forgetting = ref(false)
const initialising = ref(false)
const confirmForget = ref(false)
const confirmPanel = ref<HTMLElement | null>(null)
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

async function openForgetConfirm() {
  confirmForget.value = true
  await nextTick()
  confirmPanel.value?.scrollIntoView({ block: 'nearest' })
}

async function setStartup(on: boolean) {
  startupOn.value = on
  await act(() => WispService.SetStartupEnabled(on))
  try {
    const actual = await WispService.StartupEnabled()
    startupOn.value = actual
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

async function changeUpdateChannel(channel: string) {
  if (channel === updateChannel.value || updating.value || updateReady.value) return
  const previous = updateChannel.value
  updateChannel.value = channel
  updating.value = true
  try {
    const result = await WispService.SetUpdateChannel(channel)
    if (!result.Success) {
      updateChannel.value = previous
      updateMessage.value = result.Error || 'Could not change the update channel.'
      return
    }
    updateAvailable.value = ''
    updateReady.value = false
    updateMessage.value = ''
  } catch (reason) {
    updateChannel.value = previous
    updateMessage.value = errorMessage(reason, 'Could not change the update channel.')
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
      <div class="brand">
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
      <button type="button" class="primary" @click="initialise">Try again</button>
    </section>

    <section v-else-if="!state.Paired" class="panel setup-panel">
      <div class="setup-copy">
        <h2>Set up your Bridge</h2>
        <p class="dim">
          Wisp talks directly to your Hue Bridge on the local network — no account, no cloud.
          Discover it below, then press the link button on the Bridge to pair.
        </p>
      </div>

      <p v-if="error" class="callout error" role="alert">{{ error }}</p>
      <button type="button" class="primary" :disabled="setupBusy" @click="discover">
        {{ discovering ? 'Discovering…' : 'Discover bridges' }}
      </button>
      <p v-if="setupStatus" class="setup-status" role="status">{{ setupStatus }}</p>

      <ul v-if="bridges.length" class="bridges">
        <li v-for="bridge in bridges" :key="bridge.BridgeID || bridge.IP">
          <div class="bridge-info">
            <b>{{ bridge.Name }}</b>
            <span class="dim">{{ bridge.IP || bridge.Host }} · {{ bridge.ModelID }}</span>
          </div>
          <button type="button" :disabled="setupBusy" @click="pair(bridge)">Pair</button>
        </li>
      </ul>
    </section>

    <section v-else class="layout">
      <div class="sidebar">
        <aside class="rail">
          <div class="bridge-line">
            <h2>{{ state.Bridge?.ProductName || 'Hue Bridge' }}</h2>
            <span class="dim small host">{{ state.Bridge?.Host }}</span>
            <span class="status" :class="{ off: !state.Connected }" role="status">
              <span class="status-dot" aria-hidden="true"></span>{{ connectionLabel }}
            </span>
          </div>

          <p v-if="state.Error && !state.WaitingForKey" class="error small callout connection-error">
            Wisp will keep trying to reconnect. {{ state.Error }}
          </p>
          <p v-if="error" class="error small callout" role="alert">{{ error }}</p>

          <nav v-if="sortedRooms.length" class="rooms" aria-label="Rooms">
            <button
              v-for="room in sortedRooms"
              :key="room.ID"
              type="button"
              class="room-btn"
              :class="{ active: selectedRoom && room.ID === selectedRoom.ID }"
              :aria-pressed="selectedRoom?.ID === room.ID"
              @click="selectedId = room.ID"
            >
              <span class="dot" :class="{ on: room.On }" aria-hidden="true"></span>
              <span class="room-name">{{ room.Name }}</span>
              <span class="room-state" :class="{ on: room.On }">{{ room.On ? 'On' : 'Off' }}</span>
              <span v-if="room.IsFavourite" class="room-star" aria-hidden="true">★</span>
              <span v-if="room.IsDefault" class="chip">Default</span>
            </button>
          </nav>
          <p v-else-if="state.WaitingForKey" class="dim small">Waiting for the saved Bridge key…</p>
          <p v-else-if="!state.Connected" class="dim small">Waiting for the Bridge to respond…</p>
          <p v-else class="dim small">No rooms found on this Bridge.</p>

          <div class="bridge-actions">
            <div class="segmented" role="group" aria-label="All lights">
              <button type="button" :disabled="controlsDisabled" @click="act(() => WispService.SetAll(true))">All on</button>
              <button type="button" :disabled="controlsDisabled" @click="act(() => WispService.SetAll(false))">All off</button>
            </div>
          </div>
        </aside>

        <section class="prefs" aria-label="Preferences">
          <h3>Preferences</h3>
          <div class="pref-row">
            <span>Start on login</span>
            <ToggleSwitch :checked="startupOn" :disabled="pending > 0" label="Start on login" @change="setStartup" />
          </div>

          <div class="update">
            <div class="pref-row update-channel">
              <span>Update channel</span>
              <div class="segmented small" role="group" aria-label="Update channel">
                <button
                  type="button"
                  :class="{ active: updateChannel === 'stable' }"
                  :aria-pressed="updateChannel === 'stable'"
                  :disabled="updating || updateReady"
                  @click="changeUpdateChannel('stable')"
                >Stable</button>
                <button
                  type="button"
                  :class="{ active: updateChannel === 'unstable' }"
                  :aria-pressed="updateChannel === 'unstable'"
                  :disabled="updating || updateReady"
                  @click="changeUpdateChannel('unstable')"
                >Unstable</button>
              </div>
            </div>
            <p v-if="updateMessage" class="dim small update-message" role="status">{{ updateMessage }}</p>
            <div class="row-btns">
              <button type="button" class="ghost" :disabled="updating" @click="checkForUpdate(false)">Check for updates</button>
              <button v-if="updateAvailable" type="button" class="primary" :disabled="updating" @click="installUpdate">
                Update to {{ updateAvailable }}
              </button>
              <button v-if="updateReady" type="button" class="primary" :disabled="updating" @click="restartForUpdate">
                Finish update
              </button>
            </div>
          </div>

          <p v-if="logPath" class="logline" tabindex="0" :title="logPath">{{ logPath }}</p>

          <div class="prefs-foot">
            <span v-if="appVersion" class="dim small">Wisp {{ appVersion }}</span>
            <button type="button" class="forget-link" :disabled="forgetting || pending > 0" @click="openForgetConfirm">Forget bridge</button>
          </div>

          <div v-if="confirmForget" ref="confirmPanel" class="confirm" role="alertdialog" aria-labelledby="forget-title">
            <p id="forget-title">Forget this Bridge? Its pairing and room preferences will be removed.</p>
            <div class="row-btns">
              <button type="button" class="danger-solid" :disabled="forgetting || pending > 0" @click="forget">
                {{ forgetting ? 'Forgetting…' : 'Forget bridge' }}
              </button>
              <button type="button" class="ghost" :disabled="forgetting" @click="confirmForget = false">Cancel</button>
            </div>
          </div>
        </section>
      </div>

      <div class="pane">
        <template v-if="selectedRoom">
          <div class="pane-head">
            <h2>{{ selectedRoom.Name }}</h2>
            <div class="room-toggle">
              <span class="state-label" :class="{ on: selectedRoom.On }">{{ selectedRoom.On ? 'On' : 'Off' }}</span>
              <ToggleSwitch
                :checked="selectedRoom.On"
                :disabled="controlsDisabled"
                :label="`Turn ${selectedRoom.Name} ${selectedRoom.On ? 'off' : 'on'}`"
                @change="toggleSelectedRoom"
              />
            </div>
          </div>

          <div class="pane-actions">
            <button
              type="button"
              class="toggle-chip"
              :class="{ active: selectedRoom.IsFavourite }"
              :aria-pressed="selectedRoom.IsFavourite"
              :disabled="pending > 0"
              @click="toggleSelectedFavourite"
            >
              <span aria-hidden="true">{{ selectedRoom.IsFavourite ? '★' : '☆' }}</span> Favourite
            </button>
            <button
              type="button"
              class="toggle-chip"
              :class="{ active: selectedRoom.IsDefault }"
              :aria-pressed="selectedRoom.IsDefault"
              :disabled="selectedRoom.IsDefault || pending > 0"
              @click="setSelectedDefault"
            >
              <span v-if="selectedRoom.IsDefault" aria-hidden="true">✓</span>
              {{ selectedRoom.IsDefault ? 'Default room' : 'Set as default' }}
            </button>
          </div>

          <RangeControl
            v-if="selectedRoom.SupportsDimming"
            label="Brightness"
            :value="Math.round(selectedRoom.Brightness)"
            :min="1"
            :max="100"
            unit="%"
            :disabled="controlsDisabled"
            @change="patchRoom({ HasBrightness: true, Brightness: $event })"
          />

          <RangeControl
            v-if="selectedRoom.SupportsTemp && selectedRoom.HasTemp && selectedRoom.Mirek > 0"
            label="Colour temperature"
            :value="clampedKelvin(selectedRoom.Mirek, roomKelvinRange.minK, roomKelvinRange.maxK)"
            :min="roomKelvinRange.minK"
            :max="roomKelvinRange.maxK"
            unit="K"
            temperature
            :disabled="controlsDisabled"
            @change="patchRoom({ HasMirek: true, Mirek: toMirek($event) })"
          />

          <div v-if="selectedRoom.SupportsColor" class="ctl">
            <span>Colour</span>
            <div class="swatches">
              <button
                v-for="preset in presets"
                :key="preset.Hex"
                type="button"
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
                :aria-label="`Custom colour for ${selectedRoom.Name}`"
                title="Custom colour"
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
        <section v-else-if="!state.Connected" class="empty-state">
          <h2>Connecting to your Bridge</h2>
          <p class="dim">Wisp will show your rooms and lights as soon as {{ state.Bridge?.Host || 'the Bridge' }} responds.</p>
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
  max-width: 1320px;
  height: 100vh;
  height: 100dvh;
  min-height: 0;
  margin: 0 auto;
  overflow: hidden;
  padding: clamp(0.9rem, 2.2vh, 1.35rem) clamp(0.9rem, 2.5vw, 2rem);
  color: var(--text);
}

.head {
  display: flex;
  flex: none;
  align-items: center;
  gap: 0.75rem;
  min-width: 0;
  margin-bottom: clamp(0.75rem, 2vh, 1.1rem);
}

.brand {
  min-width: 0;
}

.mark {
  width: 42px;
  height: 42px;
  flex: none;
  filter: drop-shadow(0 0 16px rgba(95, 210, 251, 0.42));
  animation: orb-breathe 4.5s ease-in-out infinite;
}

h1 {
  margin: 0;
  font-size: 1.55rem;
  line-height: 1.1;
  letter-spacing: -0.03em;
}

h2 {
  margin: 0 0 0.4rem;
  font-size: 1.25rem;
  line-height: 1.25;
}

h3 {
  margin: 1.05rem 0 0.5rem;
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 700;
  letter-spacing: 0.09em;
  text-transform: uppercase;
}

.tag {
  margin: 0.18rem 0 0;
  overflow: hidden;
  color: var(--muted);
  font-size: 0.84rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dim {
  color: var(--muted);
  font-size: 0.88rem;
  line-height: 1.5;
}

.small {
  font-size: 0.76rem;
}

.error {
  color: var(--danger);
  font-size: 0.82rem;
  line-height: 1.45;
}

.callout {
  margin: 0.45rem 0 0;
  padding: 0.55rem 0.65rem;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: rgba(255, 255, 255, 0.03);
  line-height: 1.45;
}

.callout.error {
  border-color: rgba(255, 157, 138, 0.25);
  background: rgba(255, 157, 138, 0.07);
  color: #f4c4bb;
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
  max-width: 36rem;
  max-height: 100%;
  margin: auto;
  overflow-y: auto;
  padding: clamp(1.1rem, 3vw, 1.75rem);
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--panel);
  box-shadow: 0 24px 80px rgba(0, 0, 0, 0.24);
  animation: wisp-enter 0.35s ease both;
  scrollbar-gutter: stable;
}

.setup-copy {
  margin-bottom: 1.05rem;
}

.setup-copy h2 {
  margin-bottom: 0.4rem;
}

.setup-copy p {
  margin: 0;
}

.setup-panel .callout.error {
  margin: 0 0 0.85rem;
}

.setup-status {
  margin: 0.85rem 0 0;
  color: var(--muted);
  font-size: 0.85rem;
  line-height: 1.5;
}

.startup-error .primary {
  margin-top: 1rem;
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
  flex-wrap: wrap;
  gap: 0.65rem 1rem;
  margin-top: 0.55rem;
  padding: 0.78rem 0.9rem;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: rgba(255, 255, 255, 0.025);
}

.bridge-info {
  min-width: 0;
}

.bridges li b {
  display: block;
  overflow-wrap: anywhere;
}

.bridges li span {
  display: block;
  margin-top: 0.18rem;
}

.layout {
  display: flex;
  flex: 1;
  gap: clamp(0.85rem, 2.2vw, 1.6rem);
  width: 100%;
  min-height: 0;
  overflow: hidden;
  animation: wisp-enter 0.35s ease both;
}

.sidebar {
  display: flex;
  flex: 0 1 256px;
  flex-direction: column;
  min-width: 212px;
  max-width: 296px;
  min-height: 0;
  overflow-y: auto;
  padding-right: 0.2rem;
  scrollbar-gutter: stable;
}

.rail,
.prefs {
  flex: none;
}

.rail {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  min-width: 0;
}

.bridge-line {
  margin-bottom: 0.35rem;
}

.bridge-line h2 {
  margin: 0 0 0.15rem;
  overflow-wrap: anywhere;
  font-size: 1.02rem;
  line-height: 1.3;
}

.host {
  display: block;
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 0.78rem;
  line-height: 1.4;
}

.status {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  margin-top: 0.55rem;
  padding: 0.18rem 0.6rem;
  border: 1px solid rgba(140, 224, 176, 0.35);
  border-radius: 999px;
  background: rgba(140, 224, 176, 0.07);
  color: #baf0d1;
  font-size: 0.72rem;
  font-weight: 600;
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

.rooms {
  display: flex;
  flex-direction: column;
  gap: 0.22rem;
}

.room-btn {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  width: 100%;
  min-width: 0;
  padding: 0.5rem 0.65rem;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text);
  font-size: 0.86rem;
  font-weight: 500;
  text-align: left;
  transition: border-color 0.15s ease, background 0.15s ease, color 0.15s ease;
}

.room-btn:hover:not(:disabled) {
  border-color: var(--border);
  background: rgba(255, 255, 255, 0.04);
  color: var(--text);
}

.room-btn:active:not(:disabled) {
  transform: none;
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
  flex: none;
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 600;
}

.room-state.on {
  color: var(--accent-bright);
}

.room-star {
  flex: none;
  color: #ffd166;
  font-size: 0.76rem;
  line-height: 1;
}

.chip {
  flex: none;
  padding: 0.04rem 0.38rem;
  border: 1px solid var(--accent-border);
  border-radius: 999px;
  color: var(--accent-bright);
  font-size: 0.63rem;
  line-height: 1.35;
}

.bridge-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.4rem;
  margin-top: 0.55rem;
}

.segmented {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.03);
}

.segmented button {
  height: 28px;
  padding: 0 0.68rem;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--muted);
  font-size: 0.76rem;
  font-weight: 600;
  line-height: 1;
  box-shadow: none;
}

.segmented button:hover:not(:disabled) {
  border-color: transparent;
  background: rgba(255, 255, 255, 0.07);
  color: var(--text);
}

.segmented button.active {
  background: var(--accent-soft);
  color: var(--accent-bright);
  box-shadow: inset 0 0 0 1px var(--accent-border);
}

.segmented button.active:hover:not(:disabled) {
  background: rgba(95, 210, 251, 0.18);
  color: var(--accent-bright);
}

.segmented.small button {
  height: 25px;
  padding: 0 0.58rem;
  font-size: 0.72rem;
}

.prefs {
  margin-top: 0.75rem;
  padding-top: 0.7rem;
  border-top: 1px solid var(--border);
}

.prefs h3 {
  margin: 0 0 0.45rem;
}

.pref-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.6rem;
  min-width: 0;
  color: var(--muted-strong);
  font-size: 0.82rem;
  line-height: 1.35;
}

.pref-row > span {
  min-width: 0;
}

.update {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  margin-top: 0.45rem;
}

.update-channel {
  flex-wrap: wrap;
  row-gap: 0.35rem;
}

.update-message {
  margin: 0;
  line-height: 1.4;
}

.row-btns {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.logline {
  margin: 0.55rem 0 0;
  overflow-wrap: anywhere;
  color: var(--muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.7rem;
  line-height: 1.45;
  cursor: text;
  user-select: text;
}

.prefs-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-top: 0.55rem;
  padding-top: 0.5rem;
  border-top: 1px solid rgba(255, 255, 255, 0.07);
}

.forget-link {
  margin-left: auto;
  padding: 0.1rem 0.05rem;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: rgba(255, 157, 138, 0.85);
  font-size: 0.74rem;
  font-weight: 500;
  line-height: 1.3;
}

.forget-link:hover:not(:disabled) {
  border-color: transparent;
  background: transparent;
  color: var(--danger);
  text-decoration: underline;
}

.forget-link:active:not(:disabled) {
  transform: none;
}

.confirm {
  margin-top: 0.55rem;
  padding: 0.62rem 0.72rem;
  border: 1px solid rgba(255, 157, 138, 0.28);
  border-radius: var(--radius-sm);
  background: rgba(255, 157, 138, 0.06);
}

.confirm p {
  margin: 0 0 0.5rem;
  color: #f0c7c0;
  font-size: 0.78rem;
  line-height: 1.45;
}

.pane {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  padding-right: 0.2rem;
  scrollbar-gutter: stable;
}

.pane-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.45rem 0.85rem;
  margin-bottom: 0.5rem;
}

.pane-head h2 {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 1.35rem;
  line-height: 1.25;
}

.room-toggle {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 0.5rem;
}

.state-label {
  min-width: 1.75em;
  color: var(--muted);
  font-size: 0.8rem;
  font-weight: 600;
  text-align: right;
}

.state-label.on {
  color: var(--accent-bright);
}

.pane-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
  margin-bottom: 0.15rem;
}

.toggle-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.32rem 0.72rem;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: transparent;
  color: var(--muted-strong);
  font-size: 0.78rem;
  font-weight: 500;
  line-height: 1.3;
}

.toggle-chip:hover:not(:disabled) {
  border-color: rgba(255, 255, 255, 0.3);
  background: rgba(255, 255, 255, 0.05);
  color: var(--text);
}

.toggle-chip.active {
  border-color: var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent-bright);
}

.toggle-chip.active:hover:not(:disabled) {
  border-color: var(--accent);
  background: rgba(95, 210, 251, 0.16);
  color: var(--accent-bright);
}

.toggle-chip.active:disabled {
  opacity: 1;
  color: var(--accent-bright);
  cursor: default;
}

.ctl {
  display: block;
  margin: 1rem 0 0.1rem;
}

.ctl > span {
  display: block;
  margin-bottom: 0.45rem;
  color: var(--muted);
  font-size: 0.83rem;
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
  transition: transform 0.15s ease, border-color 0.15s ease, box-shadow 0.15s ease;
}

.swatch:hover:not(:disabled) {
  border-color: rgba(255, 255, 255, 0.65);
}

.swatch.selected {
  border-color: #eafeff;
  box-shadow: 0 0 0 2px var(--ink), 0 0 0 4px var(--accent);
}

.lights-grid {
  display: grid;
  align-items: start;
  gap: 0.7rem;
  grid-template-columns: repeat(auto-fit, minmax(min(250px, 100%), 1fr));
}

.empty-room,
.empty-state {
  color: var(--muted);
}

.empty-state {
  padding: 1.2rem 1.25rem;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
  background: rgba(255, 255, 255, 0.018);
}

.empty-state h2 {
  margin: 0 0 0.35rem;
  color: var(--text);
  font-size: 1.1rem;
}

.empty-state p {
  margin: 0;
}

.ungrouped {
  margin-top: 1.35rem;
}

.sidebar::-webkit-scrollbar,
.pane::-webkit-scrollbar,
.panel::-webkit-scrollbar,
.layout::-webkit-scrollbar {
  width: 10px;
}

.sidebar::-webkit-scrollbar-track,
.pane::-webkit-scrollbar-track,
.panel::-webkit-scrollbar-track,
.layout::-webkit-scrollbar-track {
  background: transparent;
}

.sidebar::-webkit-scrollbar-thumb,
.pane::-webkit-scrollbar-thumb,
.panel::-webkit-scrollbar-thumb,
.layout::-webkit-scrollbar-thumb {
  border: 3px solid transparent;
  border-radius: 999px;
  background: var(--border-strong);
  background-clip: content-box;
}

.sidebar::-webkit-scrollbar-thumb:hover,
.pane::-webkit-scrollbar-thumb:hover,
.panel::-webkit-scrollbar-thumb:hover,
.layout::-webkit-scrollbar-thumb:hover {
  background: rgba(255, 255, 255, 0.3);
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

@media (max-width: 720px) {
  .layout {
    flex-direction: column;
    overflow-y: auto;
    padding-right: 0;
    scrollbar-gutter: stable;
  }

  .sidebar {
    display: contents;
  }

  .rail {
    order: 1;
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.45rem 0.65rem;
    width: 100%;
  }

  .bridge-line {
    width: 100%;
    margin-bottom: 0;
  }

  .rail > p {
    width: 100%;
    margin-left: 0;
    margin-right: 0;
  }

  .rooms {
    flex-basis: 100%;
    flex-direction: row;
    flex-wrap: wrap;
    gap: 0.35rem;
  }

  .room-btn {
    width: auto;
    flex: 0 1 auto;
    padding: 0.42rem 0.65rem;
  }

  .bridge-actions {
    width: 100%;
    margin-top: 0.15rem;
  }

  .pane {
    order: 2;
    flex: 0 0 auto;
    width: 100%;
    min-height: auto;
    margin-top: 0.75rem;
    padding-top: 0.8rem;
    padding-right: 0;
    overflow: visible;
    border-top: 1px solid var(--border);
  }

  .prefs {
    order: 3;
    width: 100%;
    margin-top: 0.9rem;
    padding-top: 0.8rem;
  }

  .head {
    gap: 0.65rem;
    margin-bottom: 0.7rem;
  }

  .mark {
    width: 36px;
    height: 36px;
  }

  h1 {
    font-size: 1.38rem;
  }

  .tag {
    font-size: 0.79rem;
  }
}

@media (max-width: 480px) {
  .app {
    padding: 0.75rem;
  }

  .room-btn {
    padding: 0.4rem 0.58rem;
    font-size: 0.84rem;
  }

  .pane-head h2 {
    font-size: 1.2rem;
  }

  .swatch {
    width: 28px;
    height: 28px;
  }

  .lights-grid {
    gap: 0.6rem;
  }
}

@media (max-height: 540px) {
  .app {
    padding-top: 0.7rem;
    padding-bottom: 0.7rem;
  }

  .head {
    margin-bottom: 0.55rem;
  }

  .mark {
    width: 34px;
    height: 34px;
  }

  h1 {
    font-size: 1.3rem;
  }

  .tag {
    font-size: 0.76rem;
  }
}
</style>
