import '@fontsource-variable/figtree/wght.css';
import './app.css';
import './schemes.css';
import { mount } from 'svelte';
import App from './App.svelte';
import { install } from './lib/install.svelte';

const target = document.getElementById('app');
if (!target) throw new Error('index.html has no #app element');
install.start();
mount(App, { target });
