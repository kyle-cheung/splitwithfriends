import { mount } from 'svelte';
import './styles/tokens.css';
import './styles/landing-tokens.css';
import './styles/global.css';
import './styles/glass-chip.css';
import './styles/touch.css';
import App from './App.svelte';
import { installOverlays } from './lib/overlays/stack.svelte';

const target = document.getElementById('app');
if (!target) {
  throw new Error('Mount target #app not found');
}

installOverlays();
// Drop the no-script landing copy from index.html (see landingHtml.ts)
target.replaceChildren();
mount(App, { target });
