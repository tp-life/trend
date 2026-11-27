export interface Preferences {
  region: string
  language: string
  watchKeywords: string[]
}

const KEYS = {
  region: 'trendradar.pref.region',
  language: 'trendradar.pref.language',
  watch: 'trendradar.pref.watchKeywords',
}

export function getPreferences(): Preferences {
  const raw = localStorage.getItem(KEYS.watch) || ''
  return {
    region: localStorage.getItem(KEYS.region) || '',
    language: localStorage.getItem(KEYS.language) || '',
    watchKeywords: raw
      .split(/[,，]/)
      .map((item) => item.trim())
      .filter(Boolean),
  }
}

export function savePreferences(prefs: Preferences): void {
  localStorage.setItem(KEYS.region, prefs.region)
  localStorage.setItem(KEYS.language, prefs.language)
  localStorage.setItem(KEYS.watch, prefs.watchKeywords.join(','))
}
