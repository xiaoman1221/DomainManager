import { useEffect, useState } from 'react'
import { Avatar } from 'antd'
import { resolveAvatar, avatarInitial } from '../utils/avatar'

export default function AppAvatar({ email, name, size = 32, avatar }) {
  const [avatarFailed, setAvatarFailed] = useState(false)
  const [emailFailed, setEmailFailed] = useState(false)

  useEffect(() => {
    setAvatarFailed(false)
  }, [avatar])

  useEffect(() => {
    setEmailFailed(false)
  }, [email])

  // Prefer explicit third-party avatar; fall back to email avatar, then initial.
  const useExplicit = !!avatar && !avatarFailed
  const resolved = useExplicit ? avatar : (!emailFailed ? resolveAvatar(email)?.url : null)
  const initial = avatarInitial(name, email)
  return (
    <Avatar
      size={size}
      src={resolved}
      onError={() => {
        if (useExplicit) setAvatarFailed(true)
        else setEmailFailed(true)
        return true
      }}
      style={{ background: '#e7e5e4', color: '#1c1917', fontWeight: 600, flexShrink: 0 }}
    >
      {initial}
    </Avatar>
  )
}
