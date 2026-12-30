import { mount } from 'svelte';
import './styles/tokens.css';
import './styles/global.css';
import './styles/touch.css';
import App from './App.svelte';

const target = document.getElementById('app');
if (!target) {
  throw new Error('Mount target #app not found');
}

mount(App, { target });
