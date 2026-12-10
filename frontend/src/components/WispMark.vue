<template>
  <svg class="wisp-mark" viewBox="0 0 512 512" aria-hidden="true" focusable="false">
    <defs>
      <radialGradient id="wisp-mark-aura" cx="256" cy="297.04" r="273.6" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#8c6bff" stop-opacity="0.13" />
        <stop offset="0.55" stop-color="#8c6bff" stop-opacity="0.081" />
        <stop offset="1" stop-color="#8c6bff" stop-opacity="0" />
      </radialGradient>
      <radialGradient id="wisp-mark-halo" cx="256" cy="317.56" r="239.4" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#c9f9ff" stop-opacity="0.5" />
        <stop offset="0.3" stop-color="#4fd4ff" stop-opacity="0.26" />
        <stop offset="0.6" stop-color="#3b7cff" stop-opacity="0.11" />
        <stop offset="1" stop-color="#7b45ff" stop-opacity="0" />
      </radialGradient>
      <radialGradient id="wisp-mark-body" cx="256" cy="401.92" r="319.2" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#ffffff" />
        <stop offset="0.12" stop-color="#eafeff" />
        <stop offset="0.26" stop-color="#a6f0ff" />
        <stop offset="0.4" stop-color="#5fd2fb" />
        <stop offset="0.54" stop-color="#2f9bee" />
        <stop offset="0.68" stop-color="#2a6fe2" />
        <stop offset="0.82" stop-color="#3b55d4" />
        <stop offset="0.93" stop-color="#5648cc" />
        <stop offset="1" stop-color="#6a52da" />
      </radialGradient>
      <radialGradient id="wisp-mark-core" cx="256" cy="399.64" r="54.72" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#ffffff" />
        <stop offset="0.45" stop-color="#faffff" stop-opacity="0.7" />
        <stop offset="1" stop-color="#e4fcff" stop-opacity="0" />
      </radialGradient>
    </defs>
    <circle cx="256" cy="297.04" r="273.6" fill="url(#wisp-mark-aura)" />
    <circle cx="256" cy="317.56" r="239.4" fill="url(#wisp-mark-halo)" />
    <path
      d="M256 479.44 C320.98 479.44 372.28 420.16 372.28 358.6 C372.28 306.16 340.49 249.16 316.3 208.12 C291.64 164.8 274.44 98.68 290.2 34.84 C265.32 98.68 227.8 164.8 197.74 208.12 C171.77 249.16 139.72 306.16 139.72 358.6 C139.72 420.16 191.02 479.44 256 479.44 Z"
      fill="url(#wisp-mark-body)"
    />
    <ellipse cx="256" cy="399.64" rx="50.16" ry="54.72" fill="url(#wisp-mark-core)" />
  </svg>
</template>
