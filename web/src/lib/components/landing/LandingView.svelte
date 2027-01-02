<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import GlassButton from '../glass/GlassButton.svelte';
  import GlassRim from '../glass/GlassRim.svelte';
  import GlassSegmentedControl from '../glass/GlassSegmentedControl.svelte';
  import GlassSurface from '../glass/GlassSurface.svelte';
  import LegalLinks from '../LegalLinks.svelte';
  import LogoMark from '../LogoMark.svelte';
  import PhoneDemo from './PhoneDemo.svelte';
  import { createLandingDemoStore } from '../../landing/demoStore.svelte';
  import { SCENARIOS, type LandingScenarioId } from '../../landing/scenarios';
  import {
    HERO_CTA_LABEL,
    HERO_EXAMPLES,
    HERO_HEADLINE,
    HERO_SUBCOPY,
    HOW_IT_WORKS_TITLE,
  } from '../../landing/content';
  import { attachPaperGrain } from '../../landing/grain';
  import {
    getDowntownMapData,
    getTokyoMapData,
    MAP_HEIGHT,
    MAP_VIEWBOX,
    MAP_WIDTH,
    prefersReducedMotion,
    type DowntownStop,
    type MapRoutePulse,
    type MapSceneId,
  } from '../../landing/maps';
  import { interceptLinkClick } from '../../navigation';
  import { startTypewriter } from '../../landing/typewriter';

  // Short names everywhere, so the switcher always fits within the phone's width
  const demoScenarioOptions = SCENARIOS.map((s) => ({ value: s.id, label: s.shortLabel }));

  interface Props {
    onStartAuth: (mode: 'login' | 'register', expenseText?: string) => void;
    onNavigateHowItWorks: () => void;
  }

  let { onStartAuth, onNavigateHowItWorks }: Props = $props();

  const store = createLandingDemoStore(SCENARIOS);
  const tokyoMap = getTokyoMapData();
  const downtownMap = getDowntownMapData();
  /** Each scenario's backdrop, read from its seed so the map can change as soon as a switch begins. */
  const SCENE_BY_ID = Object.fromEntries(
    SCENARIOS.map((s) => [s.id, s.seed().mapScene]),
  ) as Record<LandingScenarioId, MapSceneId>;

  let grainCanvas = $state<HTMLCanvasElement | null>(null);
  let heroEl = $state<HTMLElement | null>(null);
  let phoneDemoRef = $state<{
    replayDemo: () => void;
    pauseDemo: () => void;
    selectScenario: (id: LandingScenarioId) => void;
  } | null>(null);
  let demoPlaying = $state(false);
  let activeScenarioId = $state(store.scenarioId as LandingScenarioId);

  let expenseText = $state('');
  let typedExample = $state('');
  let currentExample = $state<string>(HERO_EXAMPLES[0]);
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
  const FOOTER_BAR_HEIGHT = 44; // the in-flow footer bar under the hero on desktop
  /** Static map layers are drawn once to a bitmap at this many pixels per map unit. */
  const RASTER_SCALE_DESKTOP = 2;
  const RASTER_SCALE_STACKED = 1;

  // Responsive layout, backdrop map scale & phone zoom
  let isStacked = $state(false);
  let mapScale = $state(0.95);
  let phoneZoom = $state(1);
  let lvhProbeEl = $state<HTMLDivElement | null>(null);
  let stageTop = $state(0);

  // Static base layers swap to cached bitmaps once drawn; the inline vectors show until then, or for good on failure
  let tokyoBaseEl = $state<SVGGElement | null>(null);
  let streetsBaseEl = $state<SVGGElement | null>(null);
  let tokyoRaster = $state<string | null>(null);
  let streetsRaster = $state<string | null>(null);
  const rasterUrls: string[] = [];
  let destroyed = false;

  // The route pulse runs only while the hero is on screen and the tab is shown
  let heroOnScreen = $state(true);
  let pageHidden = $state(false);

  let activeMap = $derived(SCENE_BY_ID[activeScenarioId]);
  let pulse = $derived<MapRoutePulse | null>(
    activeMap === 'tokyo' ? tokyoMap.pulse : activeMap === 'night' ? downtownMap.pulse : null,
  );
  // Animated while idle, empty while the visitor types, a still example if they prefer less motion
  let placeholder = $derived(
    ctaFocused ? '' : reducedMotion ? currentExample : `${typedExample}|`,
  );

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
      const fitted = h - FOOTER_BAR_HEIGHT - PHONE_STAGE_CHROME - stageTop;
      phoneZoom =
        Math.max(PHONE_MIN_HEIGHT, Math.min(PHONE_MAX_HEIGHT, fitted)) / PHONE_LOGICAL_HEIGHT;
    }
  }

  function handleCtaSubmit(e: SubmitEvent): void {
    e.preventDefault();
    onStartAuth('register', expenseText);
  }

  /**
   * Draws a static map layer to a PNG once, so the browser paints one bitmap instead of thousands of polygons
   * on every frame the hero animates. Text stays out of these layers, so labels stay sharp.
   */
  async function rasterizeLayer(layer: SVGGElement, scale: number): Promise<string> {
    const width = Math.round(MAP_WIDTH * scale);
    const height = Math.round(MAP_HEIGHT * scale);
    const markup = new XMLSerializer().serializeToString(layer);
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${MAP_VIEWBOX}" width="${width}" height="${height}">${markup}</svg>`;
    const svgUrl = URL.createObjectURL(new Blob([svg], { type: 'image/svg+xml' }));
    try {
      const source = new Image();
      source.src = svgUrl;
      await source.decode();
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext('2d');
      if (!ctx) throw new Error('No 2D canvas');
      ctx.drawImage(source, 0, 0, width, height);
      const png = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'));
      if (!png || destroyed) throw new Error('Canvas export cancelled');
      const url = URL.createObjectURL(png);
      rasterUrls.push(url);
      // Decode before swapping, so the map never blinks while the bitmap loads
      const ready = new Image();
      ready.src = url;
      await ready.decode();
      if (destroyed) {
        URL.revokeObjectURL(url);
        throw new Error('Destroyed during decode');
      }
      return url;
    } finally {
      URL.revokeObjectURL(svgUrl);
    }
  }

  async function rasterizeMaps(): Promise<void> {
    const scale = isStacked ? RASTER_SCALE_STACKED : RASTER_SCALE_DESKTOP;
    try {
      if (tokyoBaseEl) {
        const url = await rasterizeLayer(tokyoBaseEl, scale);
        if (!destroyed) tokyoRaster = url;
      }
      if (streetsBaseEl && !destroyed) {
        const url = await rasterizeLayer(streetsBaseEl, scale);
        if (!destroyed) streetsRaster = url;
      }
    } catch {
      // The inline vectors stay: slower to paint, identical to look at
    }
  }

  function whenIdle(run: () => void): () => void {
    if (typeof window.requestIdleCallback === 'function') {
      const id = window.requestIdleCallback(run, { timeout: 1500 });
      return () => window.cancelIdleCallback(id);
    }
    const id = setTimeout(run, 80);
    return () => clearTimeout(id);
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

    const cancelRaster = whenIdle(() => void rasterizeMaps());

    const onVisibility = () => {
      pageHidden = document.hidden;
    };
    document.addEventListener('visibilitychange', onVisibility);
    const heroObserver = new IntersectionObserver(([entry]) => {
      heroOnScreen = entry.isIntersecting;
    });
    if (heroEl) heroObserver.observe(heroEl);

    const stopTypewriter = startTypewriter(
      HERO_EXAMPLES,
      (text, example) => {
        typedExample = text;
        currentExample = example;
      },
      () => reducedMotion || ctaFocused || expenseText.length > 0,
    );

    return () => {
      cleanupGrain?.();
      mq?.removeEventListener?.('change', onMotionChange);
      window.removeEventListener('resize', onResize);
      cancelRaster();
      document.removeEventListener('visibilitychange', onVisibility);
      heroObserver.disconnect();
      stopTypewriter();
    };
  });

  onDestroy(() => {
    destroyed = true;
    for (const url of rasterUrls) URL.revokeObjectURL(url);
    store.destroy();
  });
</script>

<div
  class="landing-root {isStacked ? 'is-stacked' : ''}"
  data-scene={activeMap}
  style="--map-scale: {mapScale}; --phone-zoom: {phoneZoom}; --stage-top: {stageTop}px;"
>
  <div bind:this={lvhProbeEl} class="lvh-probe" aria-hidden="true"></div>

  <!-- One ambient tint per scene: candlelit dinner, cool Tokyo daylight, twilight cocktail lounge -->
  <div class="paper-tint tint-dinner" aria-hidden="true"></div>
  <div class="paper-tint tint-tokyo" aria-hidden="true"></div>
  <div class="paper-tint tint-night" aria-hidden="true"></div>
  <canvas bind:this={grainCanvas} class="paper-grain" aria-hidden="true"></canvas>

  <main bind:this={heroEl} class="landing-hero">
    <div class="landing-main-area">
      <!-- Full-bleed architectural maps behind the right-hand phone stage -->
      <div class="map-backdrop" aria-hidden="true">
        <svg class="map-svg" viewBox={MAP_VIEWBOX}>
          {#snippet mapStop(stop: DowntownStop)}
            <circle
              cx={stop.cx.toFixed(1)}
              cy={stop.cy.toFixed(1)}
              r="4.2"
              fill="#f8f7f6"
              stroke="#111827"
              stroke-opacity="0.6"
              stroke-width="1.4"
            />
            <text x={stop.labelX.toFixed(1)} y={stop.labelY.toFixed(1)} text-anchor={stop.textAnchor}>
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
          {/snippet}

          <!-- Tokyo Yamanote Map -->
          <g class="map-scene map-tokyo">
            {#if tokyoRaster}
              <image href={tokyoRaster} x="-700" y="-550" width="1400" height="1100" />
            {:else}
              <g bind:this={tokyoBaseEl}>
                <mask id="tokyo-parks-cutout">
                  <rect x="-700" y="-550" width="1400" height="1100" fill="#ffffff" />
                  {#each tokyoMap.parks as park, i (i)}
                    <rect
                      x={park.x.toFixed(1)}
                      y={park.y.toFixed(1)}
                      width={park.width}
                      height={park.height}
                      rx={park.rx}
                      transform="rotate({park.rotateDeg.toFixed(1)} {park.cx.toFixed(1)} {park.cy.toFixed(1)})"
                      fill="#000000"
                    />
                  {/each}
                </mask>

                <g mask="url(#tokyo-parks-cutout)">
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
                    stroke="#ffffff"
                    stroke-opacity="0.58"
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
                </g>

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
                  stroke="#111827"
                  stroke-opacity="0.055"
                  stroke-width="17"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
                <path d={tokyoMap.bayD} fill="#111827" fill-opacity="0.055" />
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
                  stroke="#ffffff"
                  stroke-opacity="0.62"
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
                  stroke="#ffffff"
                  stroke-opacity="0.78"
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
                  stroke="#ffffff"
                  stroke-opacity="0.86"
                  stroke-width="1.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </g>
            {/if}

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

          <!-- Downtown streets, shared by Friday dinner and Night out -->
          <g class="map-scene map-streets">
            {#if streetsRaster}
              <image href={streetsRaster} x="-700" y="-550" width="1400" height="1100" />
            {:else}
              <g bind:this={streetsBaseEl}>
                <clipPath id={downtownMap.upperClipId}>
                  <path d={downtownMap.upperClipD} />
                </clipPath>
                <clipPath id={downtownMap.lowerClipId}>
                  <path d={downtownMap.lowerClipD} />
                </clipPath>
                <mask id="downtown-squares-cutout">
                  <rect x="-700" y="-550" width="1400" height="1100" fill="#ffffff" />
                  {#each downtownMap.squares as sq, i (i)}
                    <rect
                      x={sq.x.toFixed(1)}
                      y={sq.y.toFixed(1)}
                      width={sq.width}
                      height={sq.height}
                      rx={sq.rx}
                      transform="rotate({sq.rotateDeg.toFixed(1)} {sq.cx.toFixed(1)} {sq.cy.toFixed(1)})"
                      fill="#000000"
                    />
                  {/each}
                </mask>

                <g mask="url(#downtown-squares-cutout)">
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
                    stroke="#ffffff"
                    stroke-opacity="0.58"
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
                </g>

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

                <path d={downtownMap.waterFillD} fill="#111827" fill-opacity="0.055" />
                <path
                  d={downtownMap.piersD}
                  fill="#ffffff"
                  fill-opacity="0.52"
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
              </g>
            {/if}
          </g>

          <g class="map-scene map-dinner">
            {@render mapStop(downtownMap.dinnerStop)}
          </g>

          <g class="map-scene map-night">
            <path
              d={downtownMap.routeD}
              fill="none"
              stroke="#ffffff"
              stroke-opacity="0.72"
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
              {@render mapStop(stop)}
            {/each}
          </g>
        </svg>

        <!--
          One dot travels the active route: a CSS motion path over the map, in the same 1400×1100 frame as the SVG.
          Tokyo and Night out only, paused off screen or in a background tab, and gone under reduced motion.
        -->
        {#if !reducedMotion && pulse}
          <div class="map-pulse {heroOnScreen && !pageHidden ? '' : 'is-paused'}">
            <div class="map-pulse-track">
              {#key pulse}
                <span
                  class="map-pulse-dot {pulse.loop ? 'is-loop' : 'is-once'}"
                  style="offset-path: path('{pulse.d}'); --pulse-duration: {pulse.durationSec}s;"
                ></span>
              {/key}
            </div>
          </div>
        {/if}
      </div>

      <!-- Minimal Top Bar: logo mark, serif wordmark, quiet Sign in -->
      <header class="landing-top">
        <span class="landing-wordmark"><LogoMark />Receipt Club</span>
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
          <GlassSurface>
            <input
              bind:value={expenseText}
              type="text"
              maxlength="80"
              {placeholder}
              aria-label="What did you spend? For example, dinner $64"
              autocomplete="off"
              onfocus={() => (ctaFocused = true)}
              onblur={() => (ctaFocused = false)}
            />
            <GlassButton type="submit">{HERO_CTA_LABEL}</GlassButton>
          </GlassSurface>
        </form>
      </section>

      <!-- Right Live Phone Stage + Liquid Glass Demo Controls -->
      <div class="landing-stage">
        <div class="landing-controls">
          <!-- Stacked, the capsule sits mostly on bare paper: the lens would streak the grain -->
          <GlassSurface refract={!isStacked}>
            <GlassSegmentedControl
              options={demoScenarioOptions}
              value={activeScenarioId}
              label="Live phone demo scenario"
              onSelect={(id: LandingScenarioId) => phoneDemoRef?.selectScenario(id)}
            />

            <span class="landing-controls-divider" aria-hidden="true"></span>

            <button
              type="button"
              class="landing-playback"
              aria-label={demoPlaying ? 'Pause demo' : 'Play demo'}
              title={demoPlaying ? 'Pause demo' : 'Play demo'}
              onclick={() =>
                demoPlaying ? phoneDemoRef?.pauseDemo() : phoneDemoRef?.replayDemo()}
            >
              <GlassRim />
              <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
                {#if demoPlaying}
                  <rect x="4" y="3" width="2.8" height="10" rx="1" />
                  <rect x="9.2" y="3" width="2.8" height="10" rx="1" />
                {:else}
                  <path d="M5 3.6v8.8a.7.7 0 0 0 1.07.6l6.9-4.4a.7.7 0 0 0 0-1.2l-6.9-4.4A.7.7 0 0 0 5 3.6Z" />
                {/if}
              </svg>
            </button>
          </GlassSurface>
        </div>

        <div class="landing-phone-anchor">
          <PhoneDemo
            bind:this={phoneDemoRef}
            {store}
            bind:playing={demoPlaying}
            bind:activeScenarioId
          />
        </div>
      </div>

    </div>

    <!-- Its own bar under the hero, so nothing above can overlap it -->
    <footer class="landing-legal-foot">
      <a
        class="landing-how"
        href="/how-it-works"
        onclick={(e) => interceptLinkClick(e, onNavigateHowItWorks)}
      >{HOW_IT_WORKS_TITLE}</a>
      <LegalLinks variant="footer" />
    </footer>
  </main>
</div>

<style>
  .landing-root {
    --paper: #eef0f3;
    --capsule-natural: 300px;
    --u: min(calc(100vw / 1280), calc(100vh / 720));
    --cx: 76.5%;
    --foot-h: 44px; /* FOOTER_BAR_HEIGHT */
    position: relative;
    min-height: 100dvh;
    width: 100%;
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

  /* Each scene's paper colour, so map label halos blend into its tint */
  .landing-root[data-scene='dinner'] {
    --paper: #f6eee4;
  }

  .landing-root[data-scene='tokyo'] {
    --paper: #eaf0f6;
  }

  .landing-root[data-scene='night'] {
    --paper: #e8e5f5;
  }

  .paper-tint,
  .paper-grain {
    position: fixed;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }

  /* Crossfading whole layers is an opacity change the compositor handles, not a gradient repaint */
  .paper-tint {
    opacity: 0;
    transition: opacity 0.65s ease;
  }

  .landing-root[data-scene='dinner'] .tint-dinner,
  .landing-root[data-scene='tokyo'] .tint-tokyo,
  .landing-root[data-scene='night'] .tint-night {
    opacity: 1;
  }

  /* Warm amber candlelight around the phone, on toasted parchment paper */
  .tint-dinner {
    background:
      radial-gradient(54% 68% at var(--cx) 50%, #f4d3b0 0%, rgba(244, 211, 176, 0) 72%),
      radial-gradient(75% 92% at 96% 100%, #f6dec2 0%, rgba(246, 222, 194, 0) 72%),
      radial-gradient(95% 110% at 18% 36%, #fdf9f3 0%, #f6eee4 54%, #ecdcc9 100%);
  }

  /* Crisp sky-blue Tokyo daylight behind the Yamanote loop */
  .tint-tokyo {
    background:
      radial-gradient(52% 66% at var(--cx) 48%, #c5dcf7 0%, rgba(197, 220, 247, 0) 72%),
      radial-gradient(70% 88% at 94% 8%, #d6e7fa 0%, rgba(214, 231, 250, 0) 70%),
      radial-gradient(95% 110% at 18% 36%, #f6f9fd 0%, #eaf1f8 54%, #dce6f2 100%);
  }

  /* Twilight periwinkle and violet cocktail lounge on lavender-slate paper */
  .tint-night {
    background:
      radial-gradient(56% 70% at var(--cx) 46%, #c8c5f2 0%, rgba(200, 197, 242, 0) 72%),
      radial-gradient(75% 92% at 100% 0%, #dec4f0 0%, rgba(222, 196, 240, 0) 70%),
      radial-gradient(95% 110% at 18% 36%, #f2effa 0%, #e7e3f5 54%, #d6d1ec 100%);
  }

  .paper-grain {
    image-rendering: pixelated;
  }

  /* The hero fills the screen: the stage area above, the footer bar below it */
  .landing-hero {
    position: relative;
    display: flex;
    flex-direction: column;
    height: 100dvh;
    min-height: 680px;
    width: 100%;
    overflow: hidden;
    overflow: clip;
  }

  .landing-main-area {
    position: relative;
    flex: 1;
    min-height: 0;
    width: 100%;
  }

  /* Map backdrop: runs under the footer bar so the map has no seam where the bar starts */
  .map-backdrop {
    position: absolute;
    inset: 0 0 calc(-1 * var(--foot-h));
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

  .map-svg,
  .map-pulse {
    position: absolute;
    left: var(--cx);
    /* Centred on the stage area, which excludes the footer bar the backdrop runs under */
    top: calc(50% - var(--foot-h) / 2);
    width: 1400px;
    height: 1100px;
    margin: -550px 0 0 -700px;
    transform: scale(var(--map-scale, 0.95));
    overflow: visible;
    /* Dissolve the map's own top and bottom edges, so a viewport taller than the map never shows a hard line */
    -webkit-mask-image: linear-gradient(180deg, transparent 0%, #000000 12%, #000000 88%, transparent 100%);
    mask-image: linear-gradient(180deg, transparent 0%, #000000 12%, #000000 88%, transparent 100%);
  }

  /* Scenes crossfade by opacity alone: scaling would re-rasterise thousands of polygons on every frame */
  .map-scene {
    opacity: 0;
    transition: opacity 0.45s ease;
  }

  .landing-root[data-scene='tokyo'] .map-tokyo,
  .landing-root[data-scene='dinner'] :is(.map-streets, .map-dinner),
  .landing-root[data-scene='night'] :is(.map-streets, .map-night) {
    opacity: 1;
  }

  /* The route pulse: a dot and a breathing halo on a CSS motion path, in map units */
  .map-pulse {
    pointer-events: none;
    animation: map-pulse-in 0.45s ease both;
  }

  /* The map's origin is the frame's centre, so moving there lines the path's coordinates up 1:1 */
  .map-pulse-track {
    position: absolute;
    left: 0;
    top: 0;
    transform: translate(700px, 550px);
  }

  .map-pulse-dot {
    position: absolute;
    left: 0;
    top: 0;
    width: 0;
    height: 0;
    offset-rotate: 0deg;
    animation: map-pulse-loop var(--pulse-duration, 40s) linear infinite;
  }

  .map-pulse-dot.is-once {
    animation-name: map-pulse-once;
  }

  .map-pulse-dot::before,
  .map-pulse-dot::after {
    content: '';
    position: absolute;
    border-radius: 50%;
  }

  .map-pulse-dot::before {
    left: -12px;
    top: -12px;
    width: 24px;
    height: 24px;
    background: rgba(17, 24, 39, 0.07);
    animation: map-pulse-halo 3s ease-in-out infinite;
  }

  .map-pulse-dot::after {
    left: -5.1px;
    top: -5.1px;
    width: 10.2px;
    height: 10.2px;
    box-sizing: border-box;
    background: #ffffff;
    border: 1.5px solid rgba(17, 24, 39, 0.7);
  }

  .map-pulse.is-paused .map-pulse-dot,
  .map-pulse.is-paused .map-pulse-dot::before {
    animation-play-state: paused;
  }

  @keyframes map-pulse-in {
    from {
      opacity: 0;
    }
  }

  @keyframes map-pulse-loop {
    from {
      offset-distance: 0%;
    }
    to {
      offset-distance: 100%;
    }
  }

  /* An open route: travel it once, fade at the end, rest, start again */
  @keyframes map-pulse-once {
    0% {
      offset-distance: 0%;
      opacity: 0;
    }
    4%,
    66% {
      opacity: 1;
    }
    72% {
      offset-distance: 100%;
      opacity: 0;
    }
    100% {
      offset-distance: 100%;
      opacity: 0;
    }
  }

  @keyframes map-pulse-halo {
    0%,
    100% {
      transform: scale(0.5);
    }
    50% {
      transform: scale(1);
    }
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
    display: inline-flex;
    align-items: center;
    gap: 0.3em;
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

  /* Glass name field + dark glass button. Over bare paper, so the body needs almost no white fill. */
  .landing-cta {
    --glass-fill: 0.04;
    width: min(100%, calc(var(--u) * 432));
    height: clamp(52px, calc(var(--u) * 60), 66px);
    border-radius: 999px;
    transition: box-shadow 180ms ease;
  }

  .landing-cta:focus-within {
    box-shadow: 0 0 0 3px rgba(17, 24, 39, 0.16);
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
    --touch-input-size: clamp(16px, calc(var(--u) * 16), 17.5px);
    letter-spacing: -0.01em;
    color: var(--ink-primary);
  }

  .landing-cta input::placeholder {
    color: var(--ink-secondary);
  }

  .landing-cta :global(button) {
    height: 100%;
    padding: 0 clamp(18px, calc(var(--u) * 24), 28px);
    font-size: clamp(14.5px, calc(var(--u) * 15.5), 17px);
  }

  /*
   * Liquid Glass scenario control, sitting on the map below the phone. Never wider than the phone: its equal
   * columns share whatever the play button leaves.
   */
  .landing-controls {
    --glass-option-padding: 0 3px;
    position: relative;
    z-index: 1;
    width: min(var(--capsule-natural), calc(340px * var(--phone-zoom, 1)));
    max-width: calc(340px * var(--phone-zoom, 1));
    height: 44px;
    pointer-events: auto;
  }

  .landing-controls :global(.glass-segmented) {
    flex: 1 1 0;
    min-width: 0;
    grid-template-columns: repeat(var(--count), minmax(0, 1fr));
  }

  .landing-controls :global([role='radio']) {
    padding: var(--glass-option-padding);
  }

  .landing-controls-divider {
    flex-shrink: 0;
    width: 1px;
    height: 18px;
    margin: 0 2px 0 3px;
    background: linear-gradient(
      180deg,
      rgba(17, 24, 39, 0) 0%,
      rgba(17, 24, 39, 0.26) 50%,
      rgba(17, 24, 39, 0) 100%
    );
    box-shadow: 1px 0 0 rgba(255, 255, 255, 0.6);
  }

  .landing-playback {
    --glass-rim-opacity: 0;
    flex-shrink: 0;
    color: var(--ink-primary);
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

  .landing-playback:hover {
    --glass-rim-opacity: 1;
    background: rgba(255, 255, 255, 0.24);
    box-shadow:
      inset 0 2px 3px -1px #ffffff,
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.3),
      0 0 0 0.5px rgba(17, 24, 39, 0.18),
      0 5px 10px -4px rgba(17, 24, 39, 0.26);
  }

  .landing-playback:active {
    scale: 0.92;
    box-shadow:
      inset 0 2px 5px -1px rgba(17, 24, 39, 0.24),
      0 0 0 0.5px rgba(17, 24, 39, 0.16);
  }

  .landing-playback svg {
    width: 15px;
    height: 15px;
    filter: drop-shadow(0 0 3px rgba(255, 255, 255, 0.8));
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
    position: relative;
    z-index: 4;
    flex-shrink: 0;
    height: var(--foot-h);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  /* Matches LegalLinks' footer links */
  .landing-how {
    display: inline-flex;
    align-items: center;
    min-height: 32px;
    padding: 0 10px;
    font-size: 13px;
    line-height: 1.4;
    color: var(--ink-secondary);
    transition: color var(--dur-fast) ease;
  }

  .landing-how:hover {
    color: var(--ink-primary);
    text-decoration: underline;
    text-underline-offset: 3px;
  }

  /* ── Stacked / Mobile & Portrait Layout ────────────────────────────── */
  .landing-root.is-stacked {
    --cx: 50%;
    --stack-pad: 20px; /* the hero's side padding, which the map and footer bleed back out through */
  }

  .landing-root.is-stacked .landing-hero {
    height: auto;
    min-height: 100dvh;
    padding: 0 var(--stack-pad);
    overflow: visible;
  }

  /* Ends where the stage does, so the map can be placed from its bottom edge */
  .landing-root.is-stacked .landing-main-area {
    display: flex;
    flex-direction: column;
    flex: none;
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
    height: auto;
    min-height: 44px;
    flex-wrap: wrap;
    margin: auto calc(-1 * var(--stack-pad)) 0;
    padding: 0 var(--stack-pad) env(safe-area-inset-bottom, 0px);
  }


  .landing-root.is-stacked .landing-how,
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
    --touch-input-size: 16px;
    padding: 0 10px 0 18px;
  }

  .landing-root.is-stacked .landing-cta :global(button) {
    font-size: 15px;
    padding: 0 18px;
    min-height: 44px;
  }

  .landing-root.is-stacked .landing-controls {
    --glass-label-size: 13.5px;
    --capsule-natural: 312px;
    height: 52px;
  }

  .landing-root.is-stacked .landing-playback {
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
    margin: 26px auto 22px;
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

  /* Full-bleed past the hero's side padding, so the map has no edge beside the phone. It ends at the stage, above
     the in-flow footer, so it fades out over its last 72px instead of stopping in a line */
  .landing-root.is-stacked .map-backdrop {
    inset: 0 calc(-1 * var(--stack-pad));
    -webkit-mask-image: linear-gradient(
      180deg,
      transparent 0%,
      transparent 20%,
      rgba(0, 0, 0, 0.45) 31%,
      #000000 44%,
      #000000 calc(100% - 72px),
      transparent 100%
    );
    mask-image: linear-gradient(
      180deg,
      transparent 0%,
      transparent 20%,
      rgba(0, 0, 0, 0.45) 31%,
      #000000 44%,
      #000000 calc(100% - 72px),
      transparent 100%
    );
  }

  .landing-root.is-stacked .map-svg,
  .landing-root.is-stacked .map-pulse {
    top: auto;
    /* Centred on the phone: 22px stage margin + 66px capsule block + half the scaled phone - half the 1100px map */
    bottom: calc(88px + 350px * var(--phone-zoom, 1) - 550px);
    margin-top: 0;
  }

  @media (prefers-reduced-motion: reduce) {
    .paper-tint,
    .map-scene,
    .landing-playback,
    .landing-cta {
      transition-duration: 0.01ms !important;
      animation-duration: 0.01ms !important;
    }

    .map-pulse {
      display: none;
    }
  }
</style>
