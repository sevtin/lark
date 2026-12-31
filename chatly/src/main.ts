import { createApp } from 'vue'
import App from './App.vue'
import './styles/app.css'
import { applyPalette } from './styles/theme'
applyPalette()
createApp(App).mount('#app')
