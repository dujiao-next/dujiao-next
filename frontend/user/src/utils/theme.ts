import { ref, watch } from 'vue'

// 只记录用户主动点击切换后的选择；站点默认主题不写入，避免把默认值当成用户偏好
const THEME_CHOICE_KEY = 'dujiao_theme_choice'

type Theme = 'light' | 'dark'
export type ThemeMode = 'light' | 'dark' | 'system'

const isTheme = (value: unknown): value is Theme => value === 'light' || value === 'dark'

const getSystemTheme = (): Theme => {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

const getSavedTheme = (): Theme | null => {
    try {
        const saved = localStorage.getItem(THEME_CHOICE_KEY)
        return isTheme(saved) ? saved : null
    } catch {
        return null
    }
}

// 站点默认暗色：站点配置返回前先按 dark 渲染，配置到达后由 initTheme 校正
const theme = ref<Theme>(getSavedTheme() ?? 'dark')

const applyTheme = (newTheme: Theme) => {
    const root = document.documentElement
    root.classList.toggle('dark', newTheme === 'dark')
}

const resolveMode = (mode: unknown): Theme => {
    if (mode === 'light' || mode === 'dark') return mode
    if (mode === 'system') return getSystemTheme()
    return 'dark'
}

/**
 * 站点配置加载后调用：用户手动选择过主题就尊重用户，否则使用站点默认主题。
 * 未配置时回落到 dark，与后台「默认主题」的默认值保持一致。
 */
export const initTheme = (mode?: unknown) => {
    if (getSavedTheme()) return
    theme.value = resolveMode(mode)
}

watch(theme, applyTheme, { immediate: true })

export const useTheme = () => {
    const toggleTheme = () => {
        const next: Theme = theme.value === 'dark' ? 'light' : 'dark'
        theme.value = next
        try {
            localStorage.setItem(THEME_CHOICE_KEY, next)
        } catch {
            // 隐私模式下 localStorage 不可写，忽略即可
        }
    }

    return {
        theme,
        toggleTheme
    }
}
