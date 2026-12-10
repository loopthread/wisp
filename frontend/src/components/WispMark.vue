<template>
  <svg class="wisp-mark" viewBox="0 0 1024 1024" aria-hidden="true" focusable="false">
    <defs>
      <linearGradient id="wisp-mark-body" x1="360" y1="180" x2="700" y2="900" gradientUnits="userSpaceOnUse">
        <stop stop-color="#FFF6E8" />
        <stop offset="0.42" stop-color="#FFD9A3" />
        <stop offset="1" stop-color="#FF9E4A" />
      </linearGradient>
      <filter id="wisp-mark-glow" x="-60%" y="-60%" width="220%" height="220%">
        <feGaussianBlur stdDeviation="26" result="blur" />
        <feMerge>
          <feMergeNode in="blur" />
          <feMergeNode in="SourceGraphic" />
        </feMerge>
      </filter>
    </defs>
    <g filter="url(#wisp-mark-glow)">
      <path d="M365 369C380 540 420 720 287 963C520 720 741 540 741 369Z" fill="url(#wisp-mark-body)" />
      <circle cx="553" cy="369" r="235" fill="url(#wisp-mark-body)" />
    </g>
    <ellipse cx="486" cy="292" rx="126" ry="92" fill="#FFFDF8" opacity=".34" />
  </svg>
</template>
