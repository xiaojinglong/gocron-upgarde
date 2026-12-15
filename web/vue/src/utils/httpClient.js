import axios from 'axios'
import { ElMessage as Message } from 'element-plus'
import router from '../router/index'
import store from '../store/index'
import Qs from 'qs'

const errorMessage = '加载失败, 请稍后再试'
// 成功状态码
const SUCCESS_CODE = 0
// 认证失败
const AUTH_ERROR_CODE = 401
// 应用未安装
const APP_NOT_INSTALL_CODE = 801
const formHeaders = { 'Content-Type': 'application/x-www-form-urlencoded' }

axios.defaults.baseURL = '/api'
axios.defaults.timeout = 10000
axios.defaults.responseType = 'json'
axios.interceptors.request.use(config => {
  config.headers['Auth-Token'] = store.getters.user.token
  return config
}, error => {
  Message.error({
    message: errorMessage
  })

  return Promise.reject(error)
})

axios.interceptors.response.use(data => {
  return data
}, error => {
  Message.error({
    message: errorMessage
  })

  return Promise.reject(error)
})

function handle (promise, next) {
  return promise.then((res) => successCallback(res, next))
    .catch((error) => failureCallback(error))
}

function checkResponseCode (code, msg) {
  switch (code) {
    // 应用未安装
    case APP_NOT_INSTALL_CODE:
      router.push('/install')
      return false
    // 认证失败
    case AUTH_ERROR_CODE:
      router.push('/user/login')
      return false
  }
  if (code !== SUCCESS_CODE) {
    Message.error({
      message: msg
    })
    return false
  }

  return true
}

function successCallback (res, next) {
  if (!checkResponseCode(res.data.code, res.data.message)) {
    return false
  }
  next?.(res.data.data, res.data.code, res.data.message)
  return true
}

function failureCallback (error) {
  Message.error({
    message: '请求失败 - ' + error
  })
  return false
}

async function interpretDownload (response, mediaType) {
  const {data: blob, status, headers} = response
  const type = blob?.type.split(';', 1)[0].trim()
  if (status === 200 && type === mediaType && blob.size > 0) {
    return {blob, disposition: headers['content-disposition']}
  }
  // The ordinary JSON envelope (including session errors) arrives as a Blob here.
  if (type === 'application/json' && blob.size < 65536) {
    const result = await blob.text().then(JSON.parse).catch(() => null)
    if ([AUTH_ERROR_CODE, APP_NOT_INSTALL_CODE].includes(result?.code)) {
      checkResponseCode(result.code, result.message)
      return {redirected: true}
    }
    if (result?.code && typeof result.message === 'string' && result.message.trim()) {
      return {error: result.message}
    }
  }
  throw new Error('Unexpected download response')
}

export default {
  get (uri, params, next) {
    const promise = axios.get(uri, {params})
    return handle(promise, next)
  },

  batchGet (uriGroup, next) {
    const requests = []
    for (let item of uriGroup) {
      let params = {}
      if (item.params !== undefined) {
        params = item.params
      }
      requests.push(axios.get(item.uri, {params}))
    }

    axios.all(requests).then(axios.spread(function (...res) {
      const result = []
      for (let item of res) {
        if (!checkResponseCode(item.data.code, item.data.message)) {
          return
        }
        result.push(item.data.data)
      }
      next(...result)
    })).catch((error) => failureCallback(error))
  },

  post (uri, data, next) {
    const promise = axios.post(uri, Qs.stringify(data), {
      headers: formHeaders
    })
    return handle(promise, next)
  },

  async postDownload (uri, data, mediaType) {
    const response = await axios.post(uri, Qs.stringify(data), {
      headers: formHeaders,
      responseType: 'blob',
      timeout: 180000,
      validateStatus: () => true
    })
    return interpretDownload(response, mediaType)
  },

  async getDownload (uri, mediaType) {
    const response = await axios.get(uri, {
      responseType: 'blob',
      timeout: 180000,
      validateStatus: () => true
    })
    return interpretDownload(response, mediaType)
  }
}
