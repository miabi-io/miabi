<script setup lang="ts">
import { useId } from 'vue'

const uid = useId()
const atmo = `auth-globe-atmo-${uid}`
const body = `auth-globe-body-${uid}`
const clip = `auth-globe-clip-${uid}`

const latitudes = [
  { cy: 760, rx: 310, ry: 50 },
  { cy: 654, rx: 291, ry: 47 },
  { cy: 561, rx: 237, ry: 38 },
  { cy: 492, rx: 155, ry: 25 },
  { cy: 457, rx: 64, ry: 10 },
]
const meridians = Array.from({ length: 7 }, (_, i) => `${(-i * 10) / 7}s`)
const arcs = [
  { d: 'M600 535 Q 490 535 470 700', delay: '0s' },
  { d: 'M520 580 Q 640 560 630 690', delay: '-1.4s' },
  { d: 'M600 535 Q 670 600 630 690', delay: '-2.8s' },
]
const pins = [
  { x: 520, y: 580, delay: '0s', name: 'paris', lx: 532, ly: 596, anchor: 'start' },
  { x: 600, y: 535, delay: '-0.8s', name: 'frankfurt', lx: 588, ly: 527, anchor: 'end' },
  { x: 630, y: 690, delay: '-1.6s', name: 'kinshasa', lx: 618, ly: 712, anchor: 'end' },
  { x: 470, y: 700, delay: '-2.3s', name: 'us-east', lx: 470, ly: 724, anchor: 'middle' },
]
const stars = [
  { x: 380, y: 70, r: 1.4, delay: '0s' },
  { x: 560, y: 120, r: 1.1, delay: '-1s' },
  { x: 620, y: 60, r: 1.6, delay: '-2.2s' },
  { x: 470, y: 200, r: 1, delay: '-3s' },
  { x: 300, y: 150, r: 1.2, delay: '-0.5s' },
  { x: 610, y: 250, r: 1.1, delay: '-2.7s' },
]
</script>

<template>
  <svg class="globe" aria-hidden="true" viewBox="0 0 656 800" preserveAspectRatio="xMaxYMax slice">
    <defs>
      <radialGradient :id="atmo" cx="580" cy="760" r="375" gradientUnits="userSpaceOnUse">
        <stop offset=".78" stop-color="#fff" stop-opacity=".16" />
        <stop offset=".83" stop-color="#fff" stop-opacity=".1" />
        <stop offset="1" stop-color="#fff" stop-opacity="0" />
      </radialGradient>
      <radialGradient :id="body" cx="500" cy="600" r="400" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#fff" stop-opacity=".14" />
        <stop offset="1" stop-color="#000" stop-opacity=".22" />
      </radialGradient>
      <clipPath :id="clip"><circle cx="580" cy="760" r="310" /></clipPath>
    </defs>
    <circle v-for="(s, i) in stars" :key="`s${i}`" class="star" :cx="s.x" :cy="s.y" :r="s.r" :style="{ animationDelay: s.delay }" />
    <circle cx="580" cy="760" r="375" :fill="`url(#${atmo})`" />
    <circle cx="580" cy="760" r="310" :fill="`url(#${body})`" stroke="rgba(255,255,255,.5)" stroke-width="1.2" />
    <g :clip-path="`url(#${clip})`">
      <ellipse v-for="(l, i) in latitudes" :key="`l${i}`" class="lat" cx="580" :cy="l.cy" :rx="l.rx" :ry="l.ry" />
      <ellipse v-for="(d, i) in meridians" :key="`m${i}`" class="meridian" cx="580" cy="760" rx="310" ry="310" :style="{ animationDelay: d }" />
    </g>
    <path v-for="(a, i) in arcs" :key="`a${i}`" class="arc" :d="a.d" />
    <path v-for="(a, i) in arcs" :key="`h${i}`" class="hop" pathLength="128" :d="a.d" :style="{ animationDelay: a.delay }" />
    <g v-for="(p, i) in pins" :key="`p${i}`">
      <circle class="pin" :cx="p.x" :cy="p.y" r="5" />
      <circle class="ring" :cx="p.x" :cy="p.y" r="5" :style="{ animationDelay: p.delay }" />
      <text class="label" :x="p.lx" :y="p.ly" :text-anchor="p.anchor">{{ p.name }}</text>
    </g>
  </svg>
</template>

<style scoped>
.globe {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
.lat {
  fill: none;
  stroke: rgba(255, 255, 255, 0.24);
  stroke-width: 1;
}
/* scaleX swings each meridian through cos(θ), which reads as the globe turning. */
.meridian {
  fill: none;
  stroke: rgba(255, 255, 255, 0.32);
  stroke-width: 1;
  transform-box: view-box;
  transform-origin: 580px 760px;
  animation: globe-turn 10s ease-in-out infinite alternate;
}
.arc {
  fill: none;
  stroke: rgba(255, 255, 255, 0.5);
  stroke-width: 1.3;
  stroke-dasharray: 3 6;
  animation: globe-flow 4s linear infinite;
}
.hop {
  fill: none;
  stroke: #fff;
  stroke-width: 2.6;
  stroke-linecap: round;
  stroke-dasharray: 8 120;
  stroke-dashoffset: 128;
  filter: drop-shadow(0 0 4px rgba(255, 255, 255, 0.8));
  animation: globe-hop 4.2s cubic-bezier(0.5, 0, 0.5, 1) infinite;
}
.pin {
  fill: #fff;
}
.label {
  fill: rgba(255, 255, 255, 0.7);
  font-size: 11px;
  font-weight: 500;
  letter-spacing: 0.04em;
}
.ring {
  fill: none;
  stroke: #fff;
  stroke-width: 1.5;
  transform-box: fill-box;
  transform-origin: center;
  animation: globe-ping 3s ease-out infinite;
}
.star {
  fill: #fff;
  opacity: 0.4;
  animation: globe-twinkle 4s ease-in-out infinite;
}
@keyframes globe-turn {
  from { transform: scaleX(1); }
  to { transform: scaleX(-1); }
}
@keyframes globe-flow {
  to { stroke-dashoffset: -90; }
}
@keyframes globe-hop {
  0% { stroke-dashoffset: 128; opacity: 0; }
  12%, 88% { opacity: 1; }
  100% { stroke-dashoffset: 0; opacity: 0; }
}
@keyframes globe-ping {
  0% { transform: scale(1); opacity: 0.9; }
  70%, 100% { transform: scale(3.2); opacity: 0; }
}
@keyframes globe-twinkle {
  0%, 100% { opacity: 0.15; }
  50% { opacity: 0.8; }
}
@media (prefers-reduced-motion: reduce) {
  .meridian, .arc, .ring, .star { animation: none; }
  .hop { display: none; }
}
</style>
