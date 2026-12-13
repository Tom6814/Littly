export interface SelfSection {
  key: 'stable' | 'recent' | 'contextual' | 'other'
  title: string
  hint: string
  body: string
}

const SECTION_META: Record<string, { key: SelfSection['key']; title: string; hint: string }> = {
  '稳定自我理解': {
    key: 'stable',
    title: '稳定自我理解',
    hint: '经由长期经历沉淀下来的底色与边界',
  },
  '近期倾向': {
    key: 'recent',
    title: '近期倾向',
    hint: '最近一段时间逐渐浮现的关注与习惯',
  },
  '关系中的不同表现': {
    key: 'contextual',
    title: '关系中的不同表现',
    hint: '面对不同的人与语境时自然呈现的侧面',
  },
}

export function parsePublicSelf(markdown?: string): SelfSection[] {
  const raw = (markdown || '').trim()
  if (!raw) return []

  const lines = raw.split(/\r?\n/)
  const sections: SelfSection[] = []
  let current: SelfSection | null = null
  const buffer: string[] = []

  const flush = () => {
    if (!current) return
    current.body = buffer.join('\n').trim()
    if (current.body) sections.push(current)
    buffer.length = 0
  }

  for (const line of lines) {
    const match = line.match(/^##\s+(.+?)\s*$/)
    if (match) {
      flush()
      const heading = match[1].trim()
      const meta = SECTION_META[heading]
      current = meta
        ? { ...meta, body: '' }
        : { key: 'other', title: heading, hint: '', body: '' }
    } else {
      if (!current) {
        current = {
          key: 'stable',
          title: '自我理解',
          hint: '',
          body: '',
        }
      }
      buffer.push(line)
    }
  }
  flush()

  return sections
}
