import { createApp } from 'vue'

import App from './app.vue'
import './style.css'

// MyGo 会用页面标题更新窗口标题，保持它与系统中的应用名一致。
document.title = import.meta.env.DEV ? 'Screen Cut Dev' : 'Screen Cut'
createApp(App).mount('#app')
