<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import LegalLinks from '../LegalLinks.svelte';
  import PhoneDemo from './PhoneDemo.svelte';
  import {
    createLandingDemoStore,
    type DemoPresetScenarioId,
  } from '../../landing/demoStore.svelte';
  import { attachPaperGrain } from '../../landing/grain';
  import {
    createCapsuleLens,
    supportsBackdropRefraction,
    type GlassLens,
  } from '../../landing/liquidGlass';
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
  let controlsEl = $state<HTMLDivElement | null>(null);
  let glassLens = $state<GlassLens | null>(null);
  let ctaInputEl = $state<HTMLInputElement | null>(null);
  let phoneDemoRef = $state<{
    replayDemo: () => void;
    onScenarioChanged: (autoPlay: boolean) => void;
    cancelAutoplay: () => void;
  } | null>(null);

  let clubNameInput = $state('');
  let placeholderIndex = $state(0);
  let ctaFocused = $state(false);
  let reducedMotion = $state(prefersReducedMotion());

  // Desktop phone sizing: a fixed-proportion phone fitted to the viewport height via CSS `zoom`
  const PHONE_LOGICAL_WIDTH = 340;
  const PHONE_LOGICAL_HEIGHT = 700;
  const PHONE_MIN_HEIGHT = 504;
  const PHONE_MAX_HEIGHT = 740;
  const PHONE_STAGE_CHROME = 112; // 44px capsule + 14px gap + 27px breathing room top and bottom
  const STACKED_MAP_MARGIN = 40;
  const STACKED_STAGE_CHROME = 86; // 52px capsule + 14px gap + 10px breathing room top and bottom
  const STACKED_MIN_ZOOM = 0.76; // below this the demo's text is too small to read
  const SIGN_IN_CLEARANCE = 40; // drops the stage where the phone and "Sign in" share horizontal space
  const SIGN_IN_OVERLAP_WIDTH = 1280;

  // Responsive layout, backdrop map scale & phone zoom
  let isStacked = $state(false);
  let mapScale = $state(0.95);
  let phoneZoom = $state(1);
  let lvhProbeEl = $state<HTMLDivElement | null>(null);
  let stageTop = $state(0);

  // Keep refraction below the bezel width: above it the lens folds the map over itself and smears
  const GLASS_BEZEL_PX = 15;
  const GLASS_REFRACTION_PX = 13;

  // Stacked, the capsule sits on bare paper: nothing to refract, and the lens would streak the grain
  let activeLens = $derived(isStacked ? null : glassLens);
  let activeMap = $derived(store.mapScene);
  let currentPlaceholder = $derived(HERO_PLACEHOLDERS[placeholderIndex]);

  function computeLayout(): void {
    if (typeof window === 'undefined') return;
    const w = window.innerWidth;
    const h = window.innerHeight;
    const stacked = w < 960 || w / Math.max(h, 1) <= 1.1 || (w < 1200 && h < 660);
    isStacked = stacked;
    if (stacked) {
      // Fit the whole phone plus capsule on one screen, with map showing on both sides. Uses 100lvh, not
      // innerHeight: iOS changes innerHeight as its toolbar collapses, which would resize the phone mid-scroll.
      const largeViewportHeight = lvhProbeEl?.offsetHeight || h;
      const fitted = Math.min(
        (w - STACKED_MAP_MARGIN * 2) / PHONE_LOGICAL_WIDTH,
        (largeViewportHeight - STACKED_STAGE_CHROME) / PHONE_LOGICAL_HEIGHT,
      );
      phoneZoom = Math.max(STACKED_MIN_ZOOM, Math.min(1, fitted));
      mapScale = phoneZoom * 0.95;
      stageTop = 0;
    } else {
      const raw = Math.min((h * 0.88) / 700, (w * 0.28) / 360);
      mapScale = Math.max(0.78, Math.min(1.12, raw));
      stageTop = w < SIGN_IN_OVERLAP_WIDTH ? SIGN_IN_CLEARANCE : 0;
      const fitted = h - PHONE_STAGE_CHROME - stageTop;
      phoneZoom =
        Math.max(PHONE_MIN_HEIGHT, Math.min(PHONE_MAX_HEIGHT, fitted)) / PHONE_LOGICAL_HEIGHT;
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

    // The lens map must match the capsule's size, which changes with layout and font loading
    const lensObserver = supportsBackdropRefraction()
      ? new ResizeObserver(() => {
          if (!controlsEl) return;
          glassLens = createCapsuleLens(
            controlsEl.offsetWidth,
            controlsEl.offsetHeight,
            GLASS_BEZEL_PX,
          );
        })
      : null;
    if (controlsEl) lensObserver?.observe(controlsEl);

    const placeholderInterval = setInterval(() => {
      if (reducedMotion || ctaFocused || clubNameInput.trim().length > 0) return;
      placeholderIndex = (placeholderIndex + 1) % HERO_PLACEHOLDERS.length;
    }, 3600);

    return () => {
      cleanupGrain?.();
      lensObserver?.disconnect();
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
  style="--map-scale: {mapScale}; --phone-zoom: {phoneZoom}; --stage-top: {stageTop}px;"
>
  <div bind:this={lvhProbeEl} class="lvh-probe" aria-hidden="true"></div>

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
    </section>

    <!-- Right Live Phone Stage + Liquid Glass Demo Controls -->
    <div bind:this={phoneStageEl} class="landing-stage">
      {#if activeLens}
        <svg class="landing-lens-defs" width="0" height="0" aria-hidden="true">
          <filter
            id="landing-glass-lens"
            filterUnits="userSpaceOnUse"
            primitiveUnits="userSpaceOnUse"
            x="0"
            y="0"
            width={activeLens.width}
            height={activeLens.height}
            color-interpolation-filters="sRGB"
          >
            <feImage
              href={activeLens.mapUrl}
              x="0"
              y="0"
              width={activeLens.width}
              height={activeLens.height}
              preserveAspectRatio="none"
              result="lens"
            />
            <feDisplacementMap
              in="SourceGraphic"
              in2="lens"
              scale={GLASS_REFRACTION_PX}
              xChannelSelector="R"
              yChannelSelector="G"
            />
          </filter>
        </svg>
      {/if}
      <div bind:this={controlsEl} class="landing-controls {activeLens ? 'has-lens' : ''}">
        <span class="landing-glass-rim" aria-hidden="true"></span>
        <div
          class="landing-scenes"
          role="radiogroup"
          aria-label="Live phone demo scenario"
          data-active={store.scenarioId}
        >
          <span class="landing-glass-pill" aria-hidden="true"></span>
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
            Night out
          </button>
        </div>

        <span class="landing-controls-divider" aria-hidden="true"></span>

        <button
          type="button"
          class="landing-replay"
          aria-label="Replay demo"
          title="Replay demo"
          onclick={handleReplay}
        >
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
        </button>
      </div>

      <div class="landing-phone-anchor">
        <PhoneDemo
          bind:this={phoneDemoRef}
          {store}
          stacked={isStacked}
          onSaveCustomClub={handleSaveCustomClub}
        />
      </div>
    </div>

    <!-- Quiet Legal Footer -->
    <footer class="landing-legal-foot">
      <LegalLinks variant="footer" />
    </footer>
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

  /* Measures the viewport with mobile browser toolbars collapsed (see computeLayout) */
  .lvh-probe {
    position: fixed;
    top: 0;
    width: 0;
    height: 100vh;
    height: 100lvh;
    visibility: hidden;
    pointer-events: none;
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
    top: 50%;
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

  /*
   * Clear Liquid Glass scenario control. The map must stay readable through it, so the body has almost
   * no white fill or blur; the rim, bevel and shadows do the work of making it look like glass.
   *
   * The body and bevel are sibling layers on purpose: an element with `backdrop-filter` becomes the
   * backdrop root for its children, which would stop the nested pill from sampling the map.
   */
  .landing-controls {
    --glass-rim: linear-gradient(
      128deg,
      #ffffff 0%,
      rgba(255, 255, 255, 0.85) 18%,
      rgba(255, 255, 255, 0.28) 42%,
      rgba(150, 176, 206, 0.42) 62%,
      rgba(255, 255, 255, 0.8) 84%,
      #ffffff 100%
    );
    position: relative;
    z-index: 1;
    isolation: isolate;
    display: inline-flex;
    align-items: center;
    height: 44px;
    padding: 4px;
    margin: 0;
    border-radius: 999px;
    pointer-events: auto;
    box-shadow:
      0 0 0 0.5px rgba(17, 24, 39, 0.2),
      0 1px 2px rgba(17, 24, 39, 0.1),
      0 12px 22px -10px rgba(17, 24, 39, 0.26);
  }

  /* Out of flow, or it would add an extra flex gap to the phone stage */
  .landing-lens-defs {
    position: absolute;
  }

  .landing-controls::before,
  .landing-controls::after,
  .landing-glass-rim {
    content: '';
    position: absolute;
    z-index: -1;
    inset: 0;
    border-radius: inherit;
    pointer-events: none;
  }

  /* Clear body: no blur at all, because even 0.5px erases the map's hairline streets in Safari */
  .landing-controls::before {
    background: linear-gradient(
      180deg,
      rgba(255, 255, 255, 0.16) 0%,
      rgba(255, 255, 255, 0.02) 50%,
      rgba(255, 255, 255, 0.1) 100%
    );
    -webkit-backdrop-filter: saturate(1.6) brightness(1.03);
    backdrop-filter: saturate(1.6) brightness(1.03);
    box-shadow:
      inset 0 2px 3px -1px rgba(255, 255, 255, 0.95),
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.34),
      inset 5px 0 7px -5px rgba(255, 255, 255, 0.9),
      inset -5px 0 7px -5px rgba(71, 105, 145, 0.26);
  }

  .landing-controls.has-lens::before {
    backdrop-filter: url('#landing-glass-lens') saturate(1.6) brightness(1.03);
  }

  /* Bevel for browsers without the lens: the curved edge smears what is behind it */
  .landing-controls::after {
    padding: 3px;
    -webkit-backdrop-filter: blur(1.5px);
    backdrop-filter: blur(1.5px);
    -webkit-mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    -webkit-mask-composite: xor;
    mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    mask-composite: exclude;
  }

  .landing-controls.has-lens::after {
    display: none;
  }

  /* Specular rim: a gradient hairline masked to the edge, brightest where light enters and leaves */
  .landing-glass-rim,
  .landing-glass-pill::before,
  .landing-replay::before {
    padding: 1.25px;
    background: var(--glass-rim);
    -webkit-mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    -webkit-mask-composite: xor;
    mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    mask-composite: exclude;
  }

  /* Above the bevel layer, which would otherwise blur it away */
  .landing-glass-rim {
    z-index: 0;
  }

  .landing-glass-pill::before,
  .landing-replay::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    pointer-events: none;
  }

  /* Equal columns let the active pill slide with pure CSS (no measuring) */
  .landing-scenes {
    position: relative;
    display: inline-grid;
    grid-template-columns: 1fr 1fr;
    height: 100%;
  }

  /* Raised clear pill. The leading edge moves faster than the trailing one, so it stretches like liquid. */
  .landing-glass-pill {
    --lead: 260ms;
    --trail: 460ms;
    position: absolute;
    z-index: 0;
    top: 0;
    bottom: 0;
    left: 0;
    right: 50%;
    border-radius: 999px;
    background: linear-gradient(
      180deg,
      rgba(255, 255, 255, 0.4) 0%,
      rgba(255, 255, 255, 0.14) 48%,
      rgba(255, 255, 255, 0.28) 100%
    );
    -webkit-backdrop-filter: brightness(1.03);
    backdrop-filter: brightness(1.03);
    box-shadow:
      inset 0 2px 3px -1px #ffffff,
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.3),
      0 0 0 0.5px rgba(17, 24, 39, 0.2),
      0 1px 2px rgba(17, 24, 39, 0.14),
      0 5px 10px -4px rgba(17, 24, 39, 0.28);
    transition:
      left var(--lead) var(--ease-out),
      right var(--trail) var(--ease-out),
      opacity 200ms ease,
      scale 200ms var(--ease-out);
    pointer-events: none;
  }

  .landing-scenes[data-active='night'] .landing-glass-pill {
    left: 50%;
    right: 0;
    transition:
      left var(--trail) var(--ease-out),
      right var(--lead) var(--ease-out),
      opacity 200ms ease,
      scale 200ms var(--ease-out);
  }

  /* A visitor's own club matches neither preset */
  .landing-scenes[data-active='custom'] .landing-glass-pill {
    opacity: 0;
    scale: 0.92;
  }

  .landing-scenes:active .landing-glass-pill {
    scale: 0.97;
  }

  /* Labels sit directly over map lines, so they carry a soft light halo instead of a foggy background */
  .landing-scenes [role='radio'],
  .landing-replay {
    color: var(--ink-primary);
  }

  .landing-scenes [role='radio'] {
    position: relative;
    z-index: 1;
    height: 100%;
    padding: 0 16px;
    border-radius: 999px;
    font-size: 13px;
    font-weight: 500;
    letter-spacing: -0.008em;
    white-space: nowrap;
    text-shadow:
      0 0 1px rgba(255, 255, 255, 0.9),
      0 0 2px rgba(255, 255, 255, 0.9),
      0 0 5px rgba(255, 255, 255, 0.85),
      0 0 10px rgba(255, 255, 255, 0.6);
  }

  .landing-controls-divider {
    width: 1px;
    height: 18px;
    margin: 0 4px 0 6px;
    background: linear-gradient(
      180deg,
      rgba(17, 24, 39, 0) 0%,
      rgba(17, 24, 39, 0.26) 50%,
      rgba(17, 24, 39, 0) 100%
    );
    box-shadow: 1px 0 0 rgba(255, 255, 255, 0.6);
  }

  .landing-replay {
    position: relative;
    width: 36px;
    height: 36px;
    padding: 0;
    border-radius: 50%;
    display: grid;
    place-items: center;
    background: transparent;
    transition:
      background 200ms ease,
      box-shadow 200ms ease,
      scale 200ms var(--ease-out);
  }

  .landing-replay::before {
    opacity: 0;
    transition: opacity 200ms ease;
  }

  .landing-replay:hover::before {
    opacity: 1;
  }

  .landing-replay:hover {
    background: rgba(255, 255, 255, 0.24);
    box-shadow:
      inset 0 2px 3px -1px #ffffff,
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.3),
      0 0 0 0.5px rgba(17, 24, 39, 0.18),
      0 5px 10px -4px rgba(17, 24, 39, 0.26);
  }

  .landing-replay:active {
    scale: 0.92;
    box-shadow:
      inset 0 2px 5px -1px rgba(17, 24, 39, 0.24),
      0 0 0 0.5px rgba(17, 24, 39, 0.16);
  }

  .landing-replay svg {
    width: 15px;
    height: 15px;
    filter: drop-shadow(0 0 3px rgba(255, 255, 255, 0.8));
    transition: transform 550ms var(--ease-out);
  }

  .landing-replay:hover svg {
    transform: rotate(-360deg);
  }

  .landing-scenes [role='radio']:focus-visible,
  .landing-replay:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 1px;
  }

  @media (prefers-reduced-transparency: reduce) {
    .landing-controls::before,
    .landing-controls.has-lens::before {
      background: #f3f4f6;
      -webkit-backdrop-filter: none;
      backdrop-filter: none;
    }

    .landing-glass-pill {
      background: #ffffff;
      -webkit-backdrop-filter: none;
      backdrop-filter: none;
    }
  }

  @media (forced-colors: active) {
    .landing-controls {
      border: 1px solid ButtonText;
    }

    .landing-scenes [aria-checked='true'] {
      outline: 2px solid Highlight;
      outline-offset: -2px;
    }
  }

  /* Right Phone Stage (flex centering, zero CSS transforms on phone) */
  .landing-stage {
    position: absolute;
    z-index: 3;
    top: 0;
    bottom: 0;
    left: calc(var(--cx) - 210px);
    width: 420px;
    padding-top: var(--stage-top, 0px);
    display: flex;
    flex-direction: column-reverse;
    align-items: center;
    justify-content: center;
    gap: 14px;
    pointer-events: none;
  }

  .landing-phone-anchor {
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: auto;
  }

  .landing-legal-foot {
    position: absolute;
    z-index: 4;
    left: 0;
    right: 0;
    bottom: 20px;
    display: flex;
    justify-content: center;
    pointer-events: none;
  }

  .landing-legal-foot :global(a) {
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
    padding: 0 20px calc(20px + env(safe-area-inset-bottom, 0px));
    display: flex;
    flex-direction: column;
    overflow: visible;
  }

  .landing-root.is-stacked .landing-top {
    position: relative;
    top: auto;
    left: auto;
    right: auto;
    width: 100%;
    max-width: 540px;
    margin: 0 auto;
    padding: 16px 0 6px;
  }

  .landing-root.is-stacked .landing-wordmark {
    font-size: 28px;
  }

  .landing-root.is-stacked .landing-legal-foot {
    position: relative;
    left: auto;
    right: auto;
    bottom: auto;
    margin-top: 22px;
    pointer-events: auto;
  }

  .landing-root.is-stacked .landing-legal-foot :global(.legal-link) {
    min-height: 44px;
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
    margin: 18px auto 0;
  }

  .landing-root.is-stacked .landing-h1 {
    font-size: clamp(46px, 13.6vw, 68px);
    line-height: 0.95;
    max-width: 9.2em;
  }

  .landing-root.is-stacked .landing-sub {
    font-size: 16px;
    margin: 14px 0 20px;
    text-wrap: pretty;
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
    height: 52px;
    padding: 4px;
  }

  .landing-root.is-stacked .landing-scenes [role='radio'] {
    height: 44px;
    padding: 0 16px;
    font-size: 13.5px;
  }

  .landing-root.is-stacked .landing-replay {
    width: 44px;
    height: 44px;
  }

  .landing-root.is-stacked .landing-stage {
    position: relative;
    left: auto;
    top: auto;
    bottom: auto;
    width: 100%;
    height: auto;
    margin: 26px auto 0;
    display: flex;
    flex-direction: column-reverse;
    justify-content: center;
    align-items: center;
    gap: 14px;
  }

  .landing-root.is-stacked .landing-phone-anchor {
    position: relative;
    left: auto;
    top: auto;
  }

  .landing-root.is-stacked .map-backdrop {
    -webkit-mask-image: linear-gradient(
      180deg,
      transparent 0%,
      transparent 20%,
      rgba(0, 0, 0, 0.45) 31%,
      #000000 44%
    );
    mask-image: linear-gradient(
      180deg,
      transparent 0%,
      transparent 20%,
      rgba(0, 0, 0, 0.45) 31%,
      #000000 44%
    );
  }

  .landing-root.is-stacked .map-svg {
    top: auto;
    /* 86px footer block + safe area + 66px capsule block + half the scaled phone height (350 * zoom) - half the 1100px map */
    bottom: calc(152px + env(safe-area-inset-bottom, 0px) + 350px * var(--phone-zoom, 1) - 550px);
    margin-top: 0;
  }

  @media (prefers-reduced-motion: reduce) {
    .paper-tint,
    .map-scene,
    .landing-replay,
    .landing-replay svg,
    .landing-scenes [role='radio'],
    .landing-scenes .landing-glass-pill,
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
