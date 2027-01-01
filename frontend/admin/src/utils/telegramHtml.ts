import DOMPurify from 'dompurify'

// Telegram 群发正文支持 Bot API HTML 子集，详情页经 v-html 预览。
// 按白名单净化并限制链接协议，避免未过滤标签或事件属性在管理后台同源执行。
export const TELEGRAM_HTML_SANITIZE_CONFIG = {
  ALLOWED_TAGS: [
    'b', 'strong', 'i', 'em', 'u', 'ins', 's', 'strike', 'del',
    'code', 'pre', 'blockquote', 'a', 'br', 'p', 'span', 'tg-spoiler',
    'ul', 'ol', 'li',
  ],
  ALLOWED_ATTR: ['href', 'class', 'expandable'],
  FORBID_ATTR: ['style', 'id'],
  ALLOW_DATA_ATTR: false,
  ALLOWED_URI_REGEXP: /^(?:https?:|mailto:|tg:)/i,
}

export function sanitizeTelegramHtml(raw: string): string {
  if (!raw) return ''

  const fragment = DOMPurify.sanitize(raw, {
    ...TELEGRAM_HTML_SANITIZE_CONFIG,
    RETURN_DOM_FRAGMENT: true,
  })
  if (!fragment) return ''
  fragment.querySelectorAll('a[href]').forEach((anchor) => {
    anchor.setAttribute('target', '_blank')
    anchor.setAttribute('rel', 'noopener noreferrer')
  })
  const holder = document.createElement('div')
  holder.appendChild(fragment)
  return holder.innerHTML
}
