import { mount } from 'svelte';
import App from './App.svelte';
import { guardDrops } from './lib/drop.svelte';
import './styles/tokens.css';

guardDrops();

export default mount(App, { target: document.getElementById('app')! });
