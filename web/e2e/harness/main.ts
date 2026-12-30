import { mount } from 'svelte';
import '../../src/styles/tokens.css';
import '../../src/styles/global.css';
import { installOverlays } from '../../src/lib/overlays/stack.svelte';
import Harness from './Harness.svelte';

installOverlays();
mount(Harness, { target: document.getElementById('app')! });
