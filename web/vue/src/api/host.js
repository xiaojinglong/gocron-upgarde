import httpClient from '../utils/httpClient'

export default {
  // 任务列表
  list (query, callback) {
    return httpClient.get('/host', query, callback)
  },

  all (query, callback) {
    httpClient.get('/host/all', {}, callback)
  },

  detail (id, callback) {
    httpClient.get(`/host/${id}`, {}, callback)
  },

  update (data, callback) {
    return httpClient.post('/host/store', data, callback)
  },

  createBundle ({name, alias, port, remark}, platform) {
    return httpClient.postDownload('/host/create-bundle', {name, alias, port, remark, platform}, 'application/zip')
  },

  createStandalone ({name, alias, port, remark}, platform) {
    return httpClient.postDownload('/host/create-standalone', {name, alias, port, remark, platform}, 'application/octet-stream')
  },

  replaceStandalone (id, minutes) {
    return httpClient.postDownload(`/host/replace-standalone/${id}`, {grace_minutes: minutes}, 'application/octet-stream')
  },

  regenerateProgram (id, platform, minutes) {
    return httpClient.postDownload(`/host/regenerate-program/${id}`, {platform, grace_minutes: minutes}, 'application/octet-stream')
  },

  programs (id, callback) {
    return httpClient.get(`/host/programs/${id}`, {}, callback)
  },

  downloadProgram (id, format) {
    return httpClient.getDownload(`/host/program/${id}`, format === 'zip' ? 'application/zip' : 'application/octet-stream')
  },

  endGrace (id, generation) {
    return httpClient.post(`/host/end-grace/${id}`, {generation})
  },

  rotateKey (id, callback) {
    return httpClient.post(`/host/rotate-key/${id}`, {}, callback)
  },

  remove (id, callback) {
    httpClient.post(`/host/remove/${id}`, {}, callback)
  },

  ping (id, callback) {
    httpClient.get(`/host/ping/${id}`, {}, callback)
  }
}
