import { ref } from 'vue'
import { getStoredToken, setStoredToken } from '@/api/client'

export type ThemeMode = 'light' | 'dark'

const THEME_KEY = 'littly_life_theme'

function loadInitialTheme(): ThemeMode {
  try {
    const saved = localStorage.getItem(THEME_KEY)
    if (saved === 'dark' || saved === 'light') return saved
  } catch {
    // ignore
  }
  return 'light'
}

export const themeMode = ref<ThemeMode>(loadInitialTheme())
export const ownerToken = ref<string>(getStoredToken())
export const tokenDialogOpen = ref(false)
export const activeEvidenceEventId = ref<string | null>(null)
export const authVersion = ref(0)

export function applyTheme(mode: ThemeMode): void {
  themeMode.value = mode
  document.documentElement.setAttribute('data-theme', mode)
  try {
    localStorage.setItem(THEME_KEY, mode)
  } catch {
    // ignore
  }
}

export function toggleTheme(): void {
  applyTheme(themeMode.value === 'light' ? 'dark' : 'light')
}

export function saveOwnerToken(token: string): void {
  setStoredToken(token)
  ownerToken.value = token.trim()
  authVersion.value += 1
  tokenDialogOpen.value = false
}

export function openEvidence(eventId: string): void {
  if (!eventId) return
  activeEvidenceEventId.value = eventId
}

export function closeEvidence(): void {
  activeEvidenceEventId.value = null
}
