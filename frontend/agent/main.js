import * as Vue from "vue"
import axios from "axios"
import VueAxios from "vue-axios"
import App from "./App.vue"
import router from "./router.js"
import globalMixin from "./mixin.js"
import { aw } from "./util.js"

import BackToButton from "./components/tg_base/BackToButton.vue"
import LoadingSpinner from "./components/LoadingSpinner.vue"
import TgButton from "./components/tg_base/TgButton.vue"
import XCircleClose from "./components/tg_base/XCircleClose.vue"

// An expired session sends the browser back to the login page. Other errors
// (403 for non-admins, 402 credit limits) are left to the caller.
axios.interceptors.response.use(
	response => response,
	error => {
		if (error?.response?.status === 401) {
			window.location = "/login"
		}
		return Promise.reject(error)
	}
)

// Pages call aw(...) as a bare global, not through this.
window.aw = aw

Vue.createApp(App)
	.use(VueAxios, axios)
	.use(router)
	.mixin(globalMixin)
	.component("LoadingSpinner", LoadingSpinner)
	.component("XCircleClose", XCircleClose)
	.component("BackToButton", BackToButton)
	.component("TgButton", TgButton)
	.mount("#app")
