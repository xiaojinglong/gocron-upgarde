export const linuxPlatforms = Object.freeze({
  'linux-amd64': 'Linux AMD64',
  'linux-arm64': 'Linux ARM64'
})

export function downloadNode ({blob, disposition}, platform, zip = false) {
  if (!Object.hasOwn(linuxPlatforms, platform)) throw new Error('Invalid platform')
  const extension = zip ? '.zip' : ''
  const pattern = new RegExp(`^attachment;\\s*filename=("?)(gocron-node-[0-9]+-${platform}${zip ? '\\.zip' : ''})\\1$`, 'i')
  const filename = disposition?.match(pattern)?.[2] ?? `gocron-node-${platform}${extension}`
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  try {
    anchor.href = url
    anchor.download = filename
    document.body.appendChild(anchor)
    anchor.click()
  } finally {
    anchor.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
