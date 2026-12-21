import './styles/app.scss';
import { createPinia } from 'pinia';
import { createApp } from 'vue';

import App from './App.vue';
import router from './router.ts';

const app = createApp(App);
app.use(createPinia());
app.use(router);
app.mount('#app');

// The installed app opens without a network (public/sw.js). Not in the desktop app, and not under the dev server.
if (import.meta.env.PROD && 'serviceWorker' in navigator && !window.v8sDesktop)
    window.addEventListener('load', () => void navigator.serviceWorker.register(`${import.meta.env.BASE_URL}sw.js`).catch(() => {}));
