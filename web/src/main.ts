import { mount } from 'svelte';
import './styles/tokens.css';
import './styles/global.css';
import App from './App.svelte';

const target = document.getElementById('app');
if (!target) {
  throw new Error('Mount target #app not found');
}

// Drop the no-script landing copy from index.html (see landingHtml.ts)
target.replaceChildren();
mount(App, { target });
