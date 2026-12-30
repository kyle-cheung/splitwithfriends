<!-- Specular rim: a gradient hairline masked to its parent's edge. The parent must be positioned. -->
<span class="glass-rim" aria-hidden="true"></span>

<style>
  .glass-rim {
    position: absolute;
    inset: 0;
    padding: 1.25px;
    border-radius: inherit;
    pointer-events: none;
    opacity: var(--glass-rim-opacity, 1);
    transition: opacity 200ms ease;
    /* Brightest where light enters and leaves */
    background: var(
      --glass-rim,
      linear-gradient(
        128deg,
        #ffffff 0%,
        rgba(255, 255, 255, 0.85) 18%,
        rgba(255, 255, 255, 0.28) 42%,
        rgba(150, 176, 206, 0.42) 62%,
        rgba(255, 255, 255, 0.8) 84%,
        #ffffff 100%
      )
    );
    -webkit-mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    -webkit-mask-composite: xor;
    mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    mask-composite: exclude;
  }
</style>
