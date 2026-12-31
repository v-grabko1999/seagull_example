<script setup lang="ts">
import logo from '@app/shared/assets/logo.svg'
import brand from '@app/shared/data/app.json'
</script>
<template>
  <div class="coast">
    <div class="brand"><img :src="logo" width="50" alt="" />{{ brand.name }}</div>
    <svg viewBox="0 0 420 550" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
      <defs>
        <linearGradient id="sky" x2="0" y2="1">
          <stop stop-color="#8fc9ce" />
          <stop offset=".6" stop-color="#ffebc6" />
        </linearGradient>
        <linearGradient id="water" x2=".1" y2="1">
          <stop stop-color="#66b9b5" />
          <stop offset="1" stop-color="#145765" />
        </linearGradient>
      </defs>
      <path fill="url(#sky)" d="M0 0H420V550H0Z" />
      <circle cx="263" cy="271" r="80" fill="#ff9661" />
      <path fill="#fff4d4" opacity=".85" d="M0 206h155l-63-6-25-10-67-3zM420 254H219l123-8 27-8 51-6z" />
      <path
        fill="#103e48"
        d="M115 150q41-1 64 21 24-24 66-22-43 10-65 40-22-29-65-39m132-38q19-1 32 10 12-11 32-11-22 7-32 19-9-12-32-18"
      />
      <path fill="#68969b" d="M0 300l74-15 52 28 27-3 75 24 192-31v75H0z" />
      <path fill="url(#water)" d="M0 336H420V550H0Z" />
      <path
        stroke="#ffdfad"
        stroke-linecap="round"
        stroke-width="4"
        d="M210 342h105m-85 9h56m-40 13h69m-108 14h55m8 18h21m-56 21h54m-28 29h18"
      />
      <path fill="#194e57" d="M0 312l92-9 60 24 54 48L0 412z" />
      <path fill="#fff8db" d="M80 222h22l8 91H71z" />
      <path fill="#e86946" d="M78 240h26l2 20H76zm-4 41h34l1 20H72z" />
      <path fill="#133d45" d="M66 222h50v6H66zm10-22h30v22H76zm-7 0 22-15 22 15zM90 174h2v15h-2z" />
      <path fill="#ffdb94" d="M81 204h9v14h-9zm12 0h8v14h-8z" />
      <path fill="#29737a" d="M0 441q110-52 231-8t189-7v124H0z" />
      <path fill="#165463" d="M0 483q93 23 234-12t186-3v82H0z" />
      <path fill="#103e48" d="M0 496q115-19 222 12t198-9v51H0z" />
    </svg>
  </div>
</template>
