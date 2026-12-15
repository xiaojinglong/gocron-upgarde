import httpClient from '../utils/httpClient'
import axios from 'axios'
import qs from 'qs'

export default {
  async store (data) {
    const response = await axios.post('/install/store', qs.stringify(data), {
      headers: {'Content-Type': 'application/x-www-form-urlencoded'}, timeout: 60000
    })
    return response.data
  },
  status (callback) {
    httpClient.get('/install/status', {}, callback)
  }
}
