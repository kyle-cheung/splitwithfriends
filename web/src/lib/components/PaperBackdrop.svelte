<!--
  The landing page's paper behind the sign-in and join pages, so their glass has something to catch. Fixed to the
  viewport: content beside it must be positioned to sit on top.
-->
<script lang="ts">
  import { attachPaperGrain } from '../landing/grain';
</script>

<div class="paper" aria-hidden="true">
  <canvas {@attach (canvas) => attachPaperGrain(canvas)}></canvas>
</div>

<style>
  /* The dinner tint and grain, both softened, with the glow behind the form */
  .paper,
  .paper canvas {
    position: fixed;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }

  .paper::before {
    content: '';
    position: absolute;
    inset: 0;
    opacity: 0.6;
    background:
      radial-gradient(var(--glow-width, 54%) 68% at 50% 56%, #f4d3b0 0%, rgba(244, 211, 176, 0) 72%),
      radial-gradient(95% 110% at 50% 36%, #fdf9f3 0%, #f6eee4 54%, #ecdcc9 100%);
  }

  .paper canvas {
    opacity: 0.6;
    image-rendering: pixelated;
  }

  @media (forced-colors: active) {
    .paper {
      display: none;
    }
  }

  @media (max-width: 767px) {
    .paper {
      --glow-width: 105%;
    }
  }
</style>
