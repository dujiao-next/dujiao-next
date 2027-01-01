import { describe, expect, it } from 'vitest'
import { sanitizeTelegramHtml } from './telegramHtml'

describe('sanitizeTelegramHtml', () => {
  const attacks: Array<[name: string, payload: string]> = [
    ['img onerror', '<img src=x onerror=alert(1)>'],
    ['a javascript:', '<a href="javascript:alert(1)">click</a>'],
    ['a 大小写混淆 javascript:', '<a href="JaVaScRiPt:alert(1)">click</a>'],
    ['带空格 javascript:', '<a href=" javascript:alert(1)">click</a>'],
    ['svg onload', '<svg onload=alert(1)></svg>'],
    ['iframe srcdoc', '<iframe srcdoc="<script>alert(1)</script>"></iframe>'],
    ['script 标签', '<script>alert(1)</script>'],
    ['formaction', '<form><button formaction="javascript:alert(1)">go</button></form>'],
    ['style 属性', '<span style="background:url(javascript:alert(1))">x</span>'],
    ['data: URI', '<a href="data:text/html,<script>alert(1)</script>">x</a>'],
    ['事件处理器', '<b onclick="alert(1)">bold</b>'],
    ['object/embed', '<object data="javascript:alert(1)"></object><embed src="javascript:alert(1)">'],
    ['base 标签', '<base href="https://evil.example/">'],
  ]

  const forbidden = [
    /\son\w+\s*=/i,
    /javascript:/i,
    /<script/i,
    /<iframe/i,
    /srcdoc/i,
    /formaction/i,
    /data:text\/html/i,
    /<object/i,
    /<embed/i,
    /<base[\s>]/i,
    /\sstyle\s*=/i,
  ]

  it.each(attacks)('中和 %s', (_name, payload) => {
    const html = sanitizeTelegramHtml(payload)
    for (const pattern of forbidden) {
      expect(html, `payload="${payload}" 输出="${html}"`).not.toMatch(pattern)
    }
  })

  it('保留常见 Telegram HTML 排版标签', () => {
    const input = [
      '<b>通知</b>',
      '<i>斜体</i>',
      '<u>下划线</u>',
      '<s>删除线</s>',
      '<code class="language-go">fmt.Println()</code>',
      '<pre>block</pre>',
      '<blockquote expandable>引用</blockquote>',
      '<tg-spoiler>剧透</tg-spoiler>',
      '<span class="tg-spoiler">隐藏</span>',
      '<a href="tg://user?id=12345">提及</a>',
    ].join('<br>')

    const html = sanitizeTelegramHtml(input)
    expect(html).toContain('<b>通知</b>')
    expect(html).toContain('<i>斜体</i>')
    expect(html).toContain('<u>下划线</u>')
    expect(html).toContain('<s>删除线</s>')
    expect(html).toContain('<code class="language-go">fmt.Println()</code>')
    expect(html).toContain('<pre>block</pre>')
    expect(html).toContain('<blockquote expandable="">引用</blockquote>')
    expect(html).toContain('<tg-spoiler>剧透</tg-spoiler>')
    expect(html).toContain('<span class="tg-spoiler">隐藏</span>')
    expect(html).toContain('href="tg://user?id=12345"')
  })

  it('为链接补充 target 和 rel', () => {
    const html = sanitizeTelegramHtml('<a href="https://example.com/notice">查看</a>')
    expect(html).toContain('href="https://example.com/notice"')
    expect(html).toContain('target="_blank"')
    expect(html).toContain('rel="noopener noreferrer"')
  })

  it('空输入返回空串', () => {
    expect(sanitizeTelegramHtml('')).toBe('')
  })
})
