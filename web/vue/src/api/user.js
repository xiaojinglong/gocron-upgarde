import httpClient from '../utils/httpClient'
import axios from 'axios'
import qs from 'qs'

async function loginResponse(request) {
  const {data} = await request
  if (data.code !== 0) throw new Error(data.message || '请求失败，请重试')
  return data.data
}

export default {
  list (query, callback) {
    httpClient.get('/user', query, callback)
  },

  detail (id, callback) {
    httpClient.get(`/user/${id}`, {}, callback)
  },

  update (data, callback) {
    httpClient.post('/user/store', data, callback)
  },

  captcha () {
    return loginResponse(axios.get('/user/captcha'))
  },

  login (fields) {
    return loginResponse(axios.post('/user/login', qs.stringify(fields), {
      headers: {'Content-Type': 'application/x-www-form-urlencoded'}
    }))
  },

  enable (id, callback) {
    return httpClient.post(`/user/enable/${id}`, {}, callback)
  },

  disable (id, callback) {
    return httpClient.post(`/user/disable/${id}`, {}, callback)
  },

  remove (id, callback) {
    httpClient.post(`/user/remove/${id}`, {}, callback)
  },

  editPassword (data, callback) {
    httpClient.post(`/user/editPassword/${data.id}`, {
      'new_password': data.new_password,
      'confirm_new_password': data.confirm_new_password
    }, callback)
  },

  editMyPassword (data, callback) {
    httpClient.post(`/user/editMyPassword`, data, callback)
  }
}
