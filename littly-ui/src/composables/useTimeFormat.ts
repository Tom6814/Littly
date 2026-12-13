export function isZeroTime(iso?: string): boolean {
  if (!iso) return true
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1
}

export function formatPrecisionTime(iso?: string, precision?: string): string {
  if (isZeroTime(iso)) return '尚未记录'
  const date = new Date(iso!)

  const y = date.getFullYear()
  const m = String(date.getMonth() + 1).padStart(2, '0')
  const d = String(date.getDate()).padStart(2, '0')
  const hh = String(date.getHours()).padStart(2, '0')
  const mm = String(date.getMinutes()).padStart(2, '0')

  switch (precision) {
    case 'unknown':
      return '时间不详'
    case 'month':
      return `${y}年${Number(m)}月`
    case 'day':
      return `${y}-${m}-${d}`
    case 'approximate':
      return `约 ${y}-${m}-${d}`
    default: {
      const now = new Date()
      const sameDay =
        now.getFullYear() === y && now.getMonth() === date.getMonth() && now.getDate() === date.getDate()
      if (sameDay) return `今天 ${hh}:${mm}`
      const sameYear = now.getFullYear() === y
      if (sameYear) return `${m}-${d} ${hh}:${mm}`
      return `${y}-${m}-${d} ${hh}:${mm}`
    }
  }
}

export function formatRelativeTime(iso?: string): string {
  if (isZeroTime(iso)) return ''
  const date = new Date(iso!)
  const diffSec = Math.floor((Date.now() - date.getTime()) / 1000)
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 30) return `${diffDay} 天前`
  return formatPrecisionTime(iso, 'day')
}

export function formatActivityLabel(activity?: string): string {
  switch ((activity || '').toUpperCase()) {
    case 'ENGAGED':
      return '清醒交谈中'
    case 'IDLE':
      return '安静独处中'
    case 'DORMANT':
      return '安静休息中'
    case 'DREAM':
      return '整理记忆中'
    default:
      return '在线'
  }
}

export function formatCertaintyLabel(certainty?: string): string {
  switch (certainty) {
    case 'confirmed':
      return '已确认'
    case 'speculative':
      return '尚在观察中'
    case 'contested':
      return '存在分歧'
    default:
      return certainty || '未标注'
  }
}

export function formatOutcomeLabel(outcome?: string): string {
  switch (outcome) {
    case 'no_change':
      return '保持现状，无需修改'
    case 'observation':
      return '记下观察，暂不改写'
    case 'revision':
      return '已形成新的自我理解'
    default:
      return outcome || '记录'
  }
}
