import axios from 'axios'
import { notify } from '../utils/toast'

const request = axios.create({
  baseURL: '/api',
  timeout: 30000,
})

request.interceptors.request.use((config) => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  return config
})

request.interceptors.response.use(
  (response) => response.data,
  async (error) => {
    const status = error.response?.status
    let msg = error.response?.data?.error
    if (!msg && error.response?.data instanceof Blob) {
      try {
        const text = await error.response.data.text()
        msg = JSON.parse(text)?.error
      } catch {
        /* ignore non-JSON blob */
      }
    }
    msg = msg || '请求失败，请稍后重试'

    const isAuthPage = /^\/(login|register)(\/|$)/.test(window.location.pathname)
    const headers = error.config?.headers
    const sent = typeof headers?.get === 'function' ? headers.get('Authorization') : (headers?.Authorization || headers?.authorization)
    const current = localStorage.getItem('token')
    if (status === 401 && !isAuthPage && current && sent === `Bearer ${current}`) {
      localStorage.removeItem('token')
      window.location.href = '/login'
    } else {
      notify('error', msg)
    }
    return Promise.reject(error)
  }
)

export default request
