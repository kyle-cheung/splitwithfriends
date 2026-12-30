<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import PhoneDemo from './PhoneDemo.svelte';
  import {
    createLandingDemoStore,
    type DemoPresetScenarioId,
  } from '../../landing/demoStore.svelte';
  import { attachPaperGrain } from '../../landing/grain';
  import {
    getDowntownMapData,
    getTokyoMapData,
    MAP_VIEWBOX,
    prefersReducedMotion,
  } from '../../landing/maps';

  /* ── Editable Hero Copy Constants ──────────────────────────────────── */
  const HERO_HEADLINE = 'Splitting the bill just got easier.';
  const HERO_SUBCOPY =
    'Add what you spent on trips or nights out. Receipt Club keeps the tab and shows who owes what.';
  const HERO_PLACEHOLDERS = [
    'Tokyo with the crew',
    'Friday night downtown',
    'Lisbon, long weekend',
  ] as const;
  const HERO_CTA_LABEL = 'Start a club';

  interface Props {
    onStartAuth: (mode: 'login' | 'register', pendingGroupName?: string) => void;
  }

  let { onStartAuth }: Props = $props();

  const store = createLandingDemoStore('tokyo');
  const tokyoMap = getTokyoMapData();
  const downtownMap = getDowntownMapData();

  let grainCanvas = $state<HTMLCanvasElement | null>(null);
  let phoneStageEl = $state<HTMLDivElement | null>(null);
  let ctaInputEl = $state<HTMLInputElement | null>(null);
  let phoneDemoRef = $state<{
    replayDemo: () => void;
    onScenarioChanged: (autoPlay: boolean) => void;
    cancelAutoplay: () => void;
  } | null>(null);

  let clubNameInput = $state('');
  let placeholderIndex = $state(0);
  let ctaFocused = $state(false);
  let demoStatus = $state<'playing' | 'interactive'>('playing');
  let reducedMotion = $state(prefersReducedMotion());

  // Responsive layout & backdrop map scale (phone itself uses native CSS sizing with zero scale/3D transform)
  let isStacked = $state(false);
  let mapScale = $state(0.95);

  let activeMap = $derived(store.mapScene);
  let currentPlaceholder = $derived(HERO_PLACEHOLDERS[placeholderIndex]);

  function computeLayout(): void {
    if (typeof window === 'undefined') return;
    const w = window.innerWidth;
    const h = window.innerHeight;
    const stacked = w < 960 || w / Math.max(h, 1) <= 1.1;
    isStacked = stacked;
    if (stacked) {
      mapScale = Math.max(0.76, Math.min(1.04, (w - 32) / 360));
    } else {
      const raw = Math.min((h * 0.88) / 700, (w * 0.28) / 360);
      mapScale = Math.max(0.78, Math.min(1.12, raw));
    }
  }

  function handleSelectScenario(id: DemoPresetScenarioId): void {
    if (store.scenarioId === id) return;
    store.switchScenario(id);
    phoneDemoRef?.onScenarioChanged(true);
  }

  function handleScenarioKeydown(e: KeyboardEvent, current: DemoPresetScenarioId): void {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' && e.key !== 'ArrowUp' && e.key !== 'ArrowDown') {
      return;
    }
    e.preventDefault();
    const next: DemoPresetScenarioId = current === 'tokyo' ? 'night' : 'tokyo';
    handleSelectScenario(next);
    const btn = document.querySelector<HTMLButtonElement>(`[data-landing-scene="${next}"]`);
    btn?.focus();
  }

  function handleReplay(): void {
    phoneDemoRef?.replayDemo();
  }

  function handleCtaSubmit(e: SubmitEvent): void {
    e.preventDefault();
    const trimmed = clubNameInput.trim();
    if (!trimmed) {
      onStartAuth('register', '');
      return;
    }

    store.startCustomClub(trimmed);
    phoneDemoRef?.onScenarioChanged(false);
    ctaInputEl?.blur();

    if (isStacked && phoneStageEl) {
      phoneStageEl.scrollIntoView({
        behavior: reducedMotion ? 'auto' : 'smooth',
        block: 'center',
      });
    }
  }

  function handleSaveCustomClub(clubName: string): void {
    onStartAuth('register', clubName);
  }

  onMount(() => {
    computeLayout();
    const cleanupGrain = grainCanvas ? attachPaperGrain(grainCanvas) : undefined;

    const mq = window.matchMedia?.('(prefers-reduced-motion: reduce)');
    const onMotionChange = () => {
      reducedMotion = mq?.matches ?? false;
    };
    mq?.addEventListener?.('change', onMotionChange);

    const onResize = () => computeLayout();
    window.addEventListener('resize', onResize, { passive: true });

    const placeholderInterval = setInterval(() => {
      if (reducedMotion || ctaFocused || clubNameInput.trim().length > 0) return;
      placeholderIndex = (placeholderIndex + 1) % HERO_PLACEHOLDERS.length;
    }, 3600);

    return () => {
      cleanupGrain?.();
      mq?.removeEventListener?.('change', onMotionChange);
      window.removeEventListener('resize', onResize);
      clearInterval(placeholderInterval);
    };
  });

  onDestroy(() => {
    store.destroy();
  });
</script>

<div
  class="landing-root {isStacked ? 'is-stacked' : ''}"
  data-scene={activeMap}
  data-map={activeMap}
  style="--map-scale: {mapScale};"
>
  <!-- Calm light paper ground + subtle Night Out warmth shift -->
  <div class="paper-tint day" aria-hidden="true"></div>
  <div class="paper-tint eve" aria-hidden="true"></div>
  <canvas bind:this={grainCanvas} class="paper-grain" aria-hidden="true"></canvas>

  <main class="landing-hero">
    <!-- Full-bleed architectural maps behind the right-hand phone stage -->
    <div class="map-backdrop" aria-hidden="true">
      <svg class="map-svg" viewBox={MAP_VIEWBOX}>
        <!-- Tokyo Yamanote Map -->
        <g class="map-scene map-tokyo">
          <path
            d={tokyoMap.fabric.baseD}
            fill="#ffffff"
            fill-opacity="0.42"
            stroke="#111827"
            stroke-opacity="0.085"
            stroke-width="0.6"
          />
          <path d={tokyoMap.fabric.solidD} fill="#111827" fill-opacity="0.03" />

          <path
            d={tokyoMap.roadsD}
            fill="none"
            stroke="#eef0f3"
            stroke-width="4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={tokyoMap.roadsD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.07"
            stroke-width="0.7"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          {#each tokyoMap.parks as park, i (i)}
            <rect
              x={park.x.toFixed(1)}
              y={park.y.toFixed(1)}
              width={park.width}
              height={park.height}
              rx={park.rx}
              transform="rotate({park.rotateDeg.toFixed(1)} {park.cx.toFixed(1)} {park.cy.toFixed(1)})"
              fill={park.fill}
              stroke="#111827"
              stroke-opacity={park.strokeOpacity}
              stroke-width="0.6"
            />
          {/each}

          <path
            d={tokyoMap.riverD}
            fill="none"
            stroke="#dfe4ea"
            stroke-width="17"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path d={tokyoMap.bayD} fill="#e1e6eb" />
          <clipPath id={tokyoMap.bayClipId}>
            <path d={tokyoMap.bayD} />
          </clipPath>
          <path
            d={tokyoMap.swellD}
            clip-path="url(#{tokyoMap.bayClipId})"
            fill="none"
            stroke="#111827"
            stroke-opacity="0.07"
            stroke-width="0.7"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={tokyoMap.coastD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.2"
            stroke-width="0.8"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          <path
            d={tokyoMap.railLinesD}
            fill="none"
            stroke="#eef0f3"
            stroke-width="3.4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={tokyoMap.railLinesD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.2"
            stroke-width="1"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          <path
            d={tokyoMap.loopD}
            fill="none"
            stroke="#f6f7f9"
            stroke-width="7"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={tokyoMap.loopD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.34"
            stroke-width="3.4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={tokyoMap.loopD}
            fill="none"
            stroke="#f6f7f9"
            stroke-width="1.5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          {#each tokyoMap.stations as st (st.key)}
            <circle
              cx={st.x.toFixed(1)}
              cy={st.y.toFixed(1)}
              r={st.r}
              fill="#f6f7f9"
              stroke="#111827"
              stroke-opacity={st.major ? 0.55 : 0.36}
              stroke-width={st.major ? 1.4 : 1}
            />
          {/each}

          {#each tokyoMap.labels as lbl (lbl.key)}
            <text x={lbl.x.toFixed(1)} y={lbl.y.toFixed(1)} text-anchor={lbl.textAnchor}>
              {lbl.name}
            </text>
            <text
              class="map-jp"
              x={lbl.x.toFixed(1)}
              y={lbl.jpY.toFixed(1)}
              text-anchor={lbl.textAnchor}
            >
              {lbl.jp}
            </text>
          {/each}
        </g>

        <!-- Downtown Night-Out Map -->
        <g class="map-scene map-night">
          <clipPath id={downtownMap.upperClipId}>
            <path d={downtownMap.upperClipD} />
          </clipPath>
          <clipPath id={downtownMap.lowerClipId}>
            <path d={downtownMap.lowerClipD} />
          </clipPath>

          <g clip-path="url(#{downtownMap.upperClipId})">
            <path
              d={downtownMap.upperFabric.baseD}
              fill="#ffffff"
              fill-opacity="0.42"
              stroke="#111827"
              stroke-opacity="0.085"
              stroke-width="0.6"
            />
            <path d={downtownMap.upperFabric.solidD} fill="#111827" fill-opacity="0.03" />
          </g>

          <g clip-path="url(#{downtownMap.lowerClipId})">
            <path
              d={downtownMap.lowerFabric.baseD}
              fill="#ffffff"
              fill-opacity="0.42"
              stroke="#111827"
              stroke-opacity="0.085"
              stroke-width="0.6"
            />
            <path d={downtownMap.lowerFabric.solidD} fill="#111827" fill-opacity="0.03" />
          </g>

          <path
            d={downtownMap.avenueD}
            fill="none"
            stroke="#f1f0f0"
            stroke-width="9"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={downtownMap.avenueD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.1"
            stroke-width="0.8"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          {#each downtownMap.squares as sq, i (i)}
            <rect
              x={sq.x.toFixed(1)}
              y={sq.y.toFixed(1)}
              width={sq.width}
              height={sq.height}
              rx={sq.rx}
              transform="rotate({sq.rotateDeg.toFixed(1)} {sq.cx.toFixed(1)} {sq.cy.toFixed(1)})"
              fill={sq.fill}
              stroke="#111827"
              stroke-opacity={sq.strokeOpacity}
              stroke-width="0.6"
            />
          {/each}

          <path d={downtownMap.waterFillD} fill="#e4e7ee" />
          <path
            d={downtownMap.piersD}
            fill="#f1f1f2"
            stroke="#111827"
            stroke-opacity="0.16"
            stroke-width="0.6"
          />
          <path
            d={downtownMap.riverD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.2"
            stroke-width="0.9"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          <path
            d={downtownMap.routeD}
            fill="none"
            stroke="#f8f7f6"
            stroke-width="7"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path
            d={downtownMap.routeD}
            fill="none"
            stroke="#111827"
            stroke-opacity="0.36"
            stroke-width="1.5"
            stroke-dasharray="1 5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />

          {#each downtownMap.stops as stop (stop.name)}
            <circle
              cx={stop.cx.toFixed(1)}
              cy={stop.cy.toFixed(1)}
              r="4.2"
              fill="#f8f7f6"
              stroke="#111827"
              stroke-opacity="0.6"
              stroke-width="1.4"
            />
            <text
              x={stop.labelX.toFixed(1)}
              y={stop.labelY.toFixed(1)}
              text-anchor={stop.textAnchor}
            >
              {stop.name}
            </text>
            <text
              class="map-time"
              x={stop.labelX.toFixed(1)}
              y={stop.timeY.toFixed(1)}
              text-anchor={stop.textAnchor}
            >
              {stop.time}
            </text>
          {/each}
        </g>
      </svg>

      <!-- Subtle live route pulse (disabled under prefers-reduced-motion) -->
      {#if !reducedMotion}
        <svg class="map-svg map-pulse" viewBox={MAP_VIEWBOX}>
          <g class="map-scene map-tokyo">
            <path id={tokyoMap.pulse.id} d={tokyoMap.pulse.d} fill="none" />
            {#each tokyoMap.pulse.tails as tail, i (i)}
              <path
                d={tokyoMap.pulse.d}
                fill="none"
                stroke="#111827"
                stroke-linecap="round"
                stroke-linejoin="round"
                pathLength="1000"
                stroke-width="2"
                stroke-opacity={tail.opacity}
                stroke-dasharray="{tail.length} {tail.gap}"
              >
                <animate
                  attributeName="stroke-dashoffset"
                  from={tail.length}
                  to={tail.length - 1000}
                  dur="{tokyoMap.pulse.durationSec}s"
                  repeatCount="indefinite"
                />
              </path>
            {/each}
            <g>
              <circle r="9" fill="#111827" fill-opacity="0.07">
                <animate attributeName="r" values="6;12;6" dur="3s" repeatCount="indefinite" />
              </circle>
              <circle r="3.6" fill="#ffffff" stroke="#111827" stroke-opacity="0.7" stroke-width="1.5" />
              <animateMotion dur="{tokyoMap.pulse.durationSec}s" repeatCount="indefinite">
                <mpath href="#{tokyoMap.pulse.id}" />
              </animateMotion>
            </g>
          </g>

          <g class="map-scene map-night">
            <path id={downtownMap.pulse.id} d={downtownMap.pulse.d} fill="none" />
            {#each downtownMap.pulse.tails as tail, i (i)}
              <path
                d={downtownMap.pulse.d}
                fill="none"
                stroke="#111827"
                stroke-linecap="round"
                stroke-linejoin="round"
                pathLength="1000"
                stroke-width="2"
                stroke-opacity={tail.opacity}
                stroke-dasharray="{tail.length} {tail.gap}"
              >
                <animate
                  attributeName="stroke-dashoffset"
                  from={tail.length}
                  to={tail.length - 1000}
                  dur="{downtownMap.pulse.durationSec}s"
                  repeatCount="indefinite"
                />
              </path>
            {/each}
            <g>
              <circle r="9" fill="#111827" fill-opacity="0.07">
                <animate attributeName="r" values="6;12;6" dur="3s" repeatCount="indefinite" />
              </circle>
              <circle r="3.6" fill="#ffffff" stroke="#111827" stroke-opacity="0.7" stroke-width="1.5" />
              <animateMotion dur="{downtownMap.pulse.durationSec}s" repeatCount="indefinite">
                <mpath href="#{downtownMap.pulse.id}" />
              </animateMotion>
            </g>
          </g>
        </svg>
      {/if}
    </div>

    <!-- Minimal Top Bar: static serif wordmark + quiet Sign in -->
    <header class="landing-top">
      <span class="landing-wordmark">Receipt Club</span>
      <button
        type="button"
        class="landing-signin"
        onclick={() => onStartAuth('login', '')}
      >
        Sign in
      </button>
    </header>

    <!-- Left Editorial Column -->
    <section class="landing-copy" aria-label="Introduction">
      <h1 class="landing-h1">{HERO_HEADLINE}</h1>
      <p class="landing-sub">{HERO_SUBCOPY}</p>

      <form class="landing-cta" onsubmit={handleCtaSubmit} novalidate>
        <input
          bind:this={ctaInputEl}
          bind:value={clubNameInput}
          type="text"
          maxlength="48"
          placeholder={currentPlaceholder}
          aria-label="Name a trip or club"
          autocomplete="off"
          onfocus={() => (ctaFocused = true)}
          onblur={() => (ctaFocused = false)}
        />
        <button type="submit">{HERO_CTA_LABEL}</button>
      </form>

      <div class="landing-controls">
        <div class="landing-scenes" role="radiogroup" aria-label="Live phone demo scenario">
          <button
            type="button"
            role="radio"
            data-landing-scene="tokyo"
            aria-checked={store.scenarioId === 'tokyo'}
            tabindex={store.scenarioId === 'tokyo' || store.scenarioId === 'custom' ? 0 : -1}
            onclick={() => handleSelectScenario('tokyo')}
            onkeydown={(e) => handleScenarioKeydown(e, 'tokyo')}
          >
            Tokyo trip
          </button>
          <button
            type="button"
            role="radio"
            data-landing-scene="night"
            aria-checked={store.scenarioId === 'night'}
            tabindex={store.scenarioId === 'night' ? 0 : -1}
            onclick={() => handleSelectScenario('night')}
            onkeydown={(e) => handleScenarioKeydown(e, 'night')}
          >
            Night out downtown
          </button>
        </div>

        <button type="button" class="landing-replay" onclick={handleReplay}>
          <svg
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            stroke-width="1.6"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <path d="M2.5 8a5.5 5.5 0 1 0 1.7-4" />
            <path d="M2.3 1.8v3h3" />
          </svg>
          <span>Replay</span>
        </button>

        <span class="landing-status" aria-live="polite">
          <span class="landing-status-dot {demoStatus === 'playing' ? 'is-live' : ''}" aria-hidden="true"></span>
          <span>{demoStatus === 'playing' ? 'Playing demo' : 'Your turn'}</span>
        </span>
      </div>
    </section>

    <!-- Right Live Phone Stage -->
    <div bind:this={phoneStageEl} class="landing-stage">
      <div class="landing-phone-anchor">
        <PhoneDemo
          bind:this={phoneDemoRef}
          {store}
          stacked={isStacked}
          onStatusChange={(s) => (demoStatus = s)}
          onSaveCustomClub={handleSaveCustomClub}
        />
      </div>
    </div>
  </main>
</div>

<style>
  .landing-root {
    --paper: #eef0f3;
    --u: min(calc(100vw / 1280), calc(100vh / 720));
    --cx: 76.5%;
    position: relative;
    height: 100dvh;
    width: 100%;
    overflow: hidden;
    overflow: clip;
    background: var(--paper);
    color: var(--ink-primary);
    font-family: var(--font-sans);
  }

  /* Calm paper ground + subtle Night Out warmth shift */
  .paper-tint,
  .paper-grain {
    position: fixed;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }

  .paper-tint {
    transition: opacity 1.1s ease;
  }

  .paper-tint.day {
    background: radial-gradient(
      90% 110% at 24% 40%,
      #f8f9fb 0%,
      #eff1f4 52%,
      #e6e9ed 100%
    );
  }

  .paper-tint.eve {
    opacity: 0;
    background:
      radial-gradient(70% 90% at 100% 0%, #e4e8f1 0%, rgba(228, 232, 241, 0) 70%),
      radial-gradient(80% 100% at 78% 100%, #f3e9e1 0%, rgba(243, 233, 225, 0) 72%),
      radial-gradient(90% 110% at 24% 40%, #faf9f8 0%, #f2f0ef 60%, #eae9ea 100%);
  }

  .landing-root[data-scene='night'] .paper-tint.eve {
    opacity: 1;
  }

  .paper-grain {
    image-rendering: pixelated;
  }

  .landing-hero {
    position: relative;
    height: 100%;
    width: 100%;
    overflow: hidden;
    overflow: clip;
  }

  /* Map backdrop */
  .map-backdrop {
    position: absolute;
    inset: 0;
    overflow: hidden;
    pointer-events: none;
    -webkit-mask-image: linear-gradient(
      90deg,
      transparent 35%,
      rgba(0, 0, 0, 0.35) 50%,
      #000000 60%
    );
    mask-image: linear-gradient(
      90deg,
      transparent 35%,
      rgba(0, 0, 0, 0.35) 50%,
      #000000 60%
    );
  }

  .map-svg {
    position: absolute;
    left: var(--cx);
    top: 50%;
    width: 1400px;
    height: 1100px;
    margin: -550px 0 0 -700px;
    transform: scale(var(--map-scale, 0.95));
    overflow: visible;
  }

  .map-scene {
    transition:
      opacity 1s ease,
      transform 1.4s var(--ease-out);
    transform-origin: 700px 550px;
  }

  .landing-root[data-map='tokyo'] .map-night,
  .landing-root[data-map='night'] .map-tokyo {
    opacity: 0;
  }

  .landing-root[data-map='tokyo'] .map-night {
    transform: scale(1.05);
  }

  .landing-root[data-map='night'] .map-tokyo {
    transform: scale(0.96);
  }

  .map-svg text {
    font-family: var(--font-mono);
    font-size: 9px;
    fill: #111827;
    fill-opacity: 0.56;
    letter-spacing: 0.01em;
    paint-order: stroke;
    stroke: var(--paper);
    stroke-width: 3px;
    stroke-opacity: 0.9;
    stroke-linejoin: round;
  }

  .map-svg .map-jp {
    font-family: 'Hiragino Sans', 'Noto Sans JP', var(--font-sans);
    font-size: 8.5px;
    fill-opacity: 0.42;
  }

  .map-svg .map-time {
    fill-opacity: 0.4;
  }

  /* Minimal Top Bar (wordmark + quiet Sign in only) */
  .landing-top {
    position: absolute;
    z-index: 6;
    top: calc(var(--u) * 34);
    left: calc(var(--u) * 88);
    right: calc(var(--u) * 44);
    display: flex;
    align-items: center;
    justify-content: space-between;
    pointer-events: none;
  }

  .landing-wordmark {
    font-family: var(--font-serif);
    font-size: clamp(26px, calc(var(--u) * 36), 44px);
    font-weight: 400;
    line-height: 1;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
    pointer-events: auto;
    user-select: none;
  }

  .landing-signin {
    pointer-events: auto;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 7px 14px;
    border-radius: 999px;
    transition:
      color 150ms ease,
      background 150ms ease;
  }

  .landing-signin:hover {
    color: var(--ink-primary);
    background: rgba(255, 255, 255, 0.72);
  }

  /* Left Editorial Column */
  .landing-copy {
    position: absolute;
    z-index: 4;
    left: calc(var(--u) * 88);
    top: 52%;
    transform: translateY(-50%);
    max-width: min(50vw, calc(var(--u) * 600));
  }

  .landing-h1 {
    font-family: var(--font-serif);
    font-weight: 400;
    font-size: clamp(48px, calc(var(--u) * 82), 98px);
    line-height: 0.98;
    letter-spacing: -0.026em;
    margin: 0 0 0 -0.026em;
    max-width: 8.2em;
    color: var(--ink-primary);
    text-wrap: balance;
  }

  .landing-sub {
    font-size: clamp(15px, calc(var(--u) * 17), 20px);
    line-height: 1.52;
    color: #374151;
    margin: calc(var(--u) * 20) 0 calc(var(--u) * 30);
    max-width: 44ch;
    letter-spacing: -0.008em;
  }

  /* Frosted Polsia Pill CTA */
  .landing-cta {
    display: flex;
    align-items: center;
    width: min(100%, calc(var(--u) * 432));
    height: clamp(52px, calc(var(--u) * 60), 66px);
    padding: 5px;
    border-radius: 999px;
    background: linear-gradient(
      180deg,
      rgba(255, 255, 255, 0.95),
      rgba(255, 255, 255, 0.74)
    );
    -webkit-backdrop-filter: blur(14px);
    backdrop-filter: blur(14px);
    box-shadow:
      0 0 0 1px rgba(255, 255, 255, 0.92),
      0 0 0 1.5px rgba(17, 24, 39, 0.05),
      0 14px 34px -14px rgba(17, 24, 39, 0.22),
      inset 0 -1px 0 rgba(17, 24, 39, 0.04);
    transition: box-shadow 180ms ease;
  }

  .landing-cta:focus-within {
    box-shadow:
      0 0 0 1px #ffffff,
      0 0 0 3px rgba(17, 24, 39, 0.16),
      0 14px 34px -14px rgba(17, 24, 39, 0.26);
  }

  .landing-cta input {
    flex: 1;
    min-width: 0;
    height: 100%;
    border: 0;
    background: none;
    outline: 0;
    padding: 0 12px 0 22px;
    font-size: clamp(15px, calc(var(--u) * 16), 17.5px);
    letter-spacing: -0.01em;
    color: var(--ink-primary);
  }

  .landing-cta input::placeholder {
    color: #6b7280;
  }

  .landing-cta button {
    height: 100%;
    padding: 0 clamp(18px, calc(var(--u) * 24), 28px);
    border-radius: 999px;
    color: #ffffff;
    font-weight: 600;
    font-size: clamp(14.5px, calc(var(--u) * 15.5), 17px);
    letter-spacing: -0.012em;
    white-space: nowrap;
    background: linear-gradient(180deg, #3a4354 0%, #1b2331 46%, #111827 100%);
    box-shadow:
      inset 0 0 0 1px #0b111d,
      inset 0 1.5px 0 rgba(255, 255, 255, 0.24),
      0 4px 10px -3px rgba(17, 24, 39, 0.45);
    transition:
      filter 150ms ease,
      transform 150ms var(--ease-out);
  }

  .landing-cta button:hover {
    filter: brightness(1.13);
  }

  .landing-cta button:active {
    transform: scale(0.975);
  }

  /* Quiet scenario switcher + Replay + calm status */
  .landing-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 14px 20px;
    margin-top: calc(var(--u) * 28);
    font-size: clamp(13px, calc(var(--u) * 14), 15px);
    color: #6b7280;
  }

  .landing-scenes {
    display: inline-flex;
    align-items: center;
    gap: 20px;
  }

  .landing-scenes [role='radio'] {
    position: relative;
    padding: 6px 0;
    letter-spacing: -0.008em;
    color: #6b7280;
    transition: color 180ms ease;
  }

  .landing-scenes [role='radio']::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 2px;
    height: 1px;
    background: currentColor;
    transform: scaleX(0);
    transform-origin: 0 50%;
    transition: transform 420ms var(--ease-out);
  }

  .landing-scenes [role='radio']:hover {
    color: var(--ink-primary);
  }

  .landing-scenes [aria-checked='true'] {
    color: var(--ink-primary);
    font-weight: 500;
  }

  .landing-scenes [aria-checked='true']::after {
    transform: scaleX(1);
  }

  .landing-replay {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 12px 0 9px;
    border-radius: 999px;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: rgba(255, 255, 255, 0.58);
    box-shadow: 0 0 0 1px rgba(17, 24, 39, 0.08);
    transition:
      background 180ms ease,
      color 180ms ease;
  }

  .landing-replay:hover {
    background: #ffffff;
    color: var(--ink-primary);
  }

  .landing-replay svg {
    width: 13px;
    height: 13px;
    transition: transform 550ms var(--ease-out);
  }

  .landing-replay:hover svg {
    transform: rotate(-180deg);
  }

  .landing-status {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: #6b7280;
    letter-spacing: -0.006em;
    user-select: none;
  }

  .landing-status-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: #9ca3af;
    transition: background 240ms ease;
  }

  .landing-status-dot.is-live {
    background: var(--pos-ink);
    box-shadow: 0 0 0 3px rgba(5, 150, 105, 0.16);
  }

  /* Right Phone Stage (native flex centering — zero CSS transforms on phone) */
  .landing-stage {
    position: absolute;
    z-index: 3;
    top: 0;
    bottom: 0;
    left: calc(var(--cx) - 210px);
    width: 420px;
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }

  .landing-phone-anchor {
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: auto;
  }

  /* ── Stacked / Mobile & Portrait Layout ────────────────────────────── */
  .landing-root.is-stacked {
    --cx: 50%;
    height: 100%;
    overflow-y: auto;
    overflow-x: clip;
    -webkit-overflow-scrolling: touch;
  }

  .landing-root.is-stacked .landing-hero {
    height: auto;
    min-height: 100dvh;
    padding: 0 20px 52px;
    display: flex;
    flex-direction: column;
    overflow: visible;
  }

  .landing-root.is-stacked .landing-top {
    position: relative;
    top: auto;
    left: auto;
    right: auto;
    padding: 20px 0 8px;
  }

  .landing-root.is-stacked .landing-wordmark {
    font-size: 30px;
  }

  .landing-root.is-stacked .landing-signin {
    min-height: 44px;
    display: inline-flex;
    align-items: center;
    padding: 0 12px;
    margin-right: -12px;
  }

  .landing-root.is-stacked .landing-copy {
    position: relative;
    left: auto;
    top: auto;
    transform: none;
    max-width: 540px;
    width: 100%;
    margin: 24px auto 0;
  }

  .landing-root.is-stacked .landing-h1 {
    font-size: clamp(44px, 12.2vw, 64px);
    line-height: 0.98;
    max-width: 9.2em;
  }

  .landing-root.is-stacked .landing-sub {
    font-size: 15.5px;
    margin: 14px 0 22px;
  }

  .landing-root.is-stacked .landing-cta {
    width: 100%;
    height: 54px;
  }

  .landing-root.is-stacked .landing-cta input {
    font-size: 16px; /* Prevents iOS Safari auto-zoom on focus */
    padding: 0 10px 0 18px;
  }

  .landing-root.is-stacked .landing-cta button {
    font-size: 15px;
    padding: 0 18px;
    min-height: 44px;
  }

  .landing-root.is-stacked .landing-controls {
    margin-top: 18px;
    gap: 10px 16px;
  }

  .landing-root.is-stacked .landing-scenes [role='radio'] {
    min-height: 44px;
    display: inline-flex;
    align-items: center;
  }

  .landing-root.is-stacked .landing-replay {
    min-height: 36px;
    padding: 0 14px 0 11px;
  }

  .landing-root.is-stacked .landing-stage {
    position: relative;
    left: auto;
    top: auto;
    bottom: auto;
    width: 100%;
    height: auto;
    margin: 28px auto 0;
    display: flex;
    justify-content: center;
    align-items: center;
  }

  .landing-root.is-stacked .landing-phone-anchor {
    position: relative;
    left: auto;
    top: auto;
  }

  .landing-root.is-stacked .map-backdrop {
    -webkit-mask-image: linear-gradient(transparent 36%, #000000 56%);
    mask-image: linear-gradient(transparent 36%, #000000 56%);
  }

  .landing-root.is-stacked .map-svg {
    top: auto;
    bottom: calc(52px + 330px - 550px);
    margin-top: 0;
  }

  @media (prefers-reduced-motion: reduce) {
    .paper-tint,
    .map-scene,
    .landing-replay svg,
    .landing-scenes [role='radio']::after,
    .landing-cta,
    .landing-cta button {
      transition-duration: 0.01ms !important;
      animation-duration: 0.01ms !important;
    }

    .map-pulse {
      display: none;
    }
  }
</style>
