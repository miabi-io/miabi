import { describe, expect, it } from 'vitest'
import { gitUrlKey, looksLikeRepoUrl } from './gitUrl'

describe('looksLikeRepoUrl', () => {
  it.each([
    'https://github.com/acme/web',
    'https://github.com/acme/web.git',
    'https://gitlab.example.com/group/sub/project',
    'http://gitea.local:3000/acme/web',
    'git@github.com:acme/web.git',
    'ssh://git@github.com/acme/web.git',
    '  https://github.com/acme/web  ',
  ])('accepts %s', (url) => {
    expect(looksLikeRepoUrl(url)).toBe(true)
  })

  it.each([
    '',
    'https://',
    'https://github.com',
    'https://github.com/',
    'https://github.com/acme',
    'https://github.com/acme/',
    'git@github.com:acme',
    'github.com/acme/web',
    'https://github.com/acme/my web',
  ])('rejects %s', (url) => {
    expect(looksLikeRepoUrl(url)).toBe(false)
  })
})

describe('gitUrlKey', () => {
  it('matches the forms the server treats as one repository', () => {
    const key = gitUrlKey('https://github.com/miabi-io/guestbook')
    for (const u of ['https://GitHub.com/miabi-io/guestbook.git', 'https://github.com:443/miabi-io/guestbook/', 'https://bot:tok@github.com/miabi-io/guestbook.git']) {
      expect(gitUrlKey(u)).toBe(key)
    }
    expect(gitUrlKey('git@github.com:miabi-io/guestbook.git')).toBe(gitUrlKey('ssh://git@github.com/miabi-io/guestbook'))
  })

  it('keeps different repositories apart', () => {
    expect(gitUrlKey('https://github.com/miabi-io/guestbook')).not.toBe(gitUrlKey('git@github.com:miabi-io/guestbook.git'))
    expect(gitUrlKey('https://github.com/miabi-io/guestbook')).not.toBe(gitUrlKey('https://github.com/miabi-io/Guestbook'))
    expect(gitUrlKey('')).toBe('')
  })
})
