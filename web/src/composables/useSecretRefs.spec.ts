import { describe, expect, it } from 'vitest'
import { secretRefNames } from './useSecretRefs'

describe('secretRefNames', () => {
  it('finds whole and embedded references, deduplicated', () => {
    expect(secretRefNames('postgres://u:${{ secrets.db_pw }}@h/${{secrets.db_pw}}?k=${{ secrets.api-key }}')).toEqual(['db_pw', 'api-key'])
  })
  it('ignores env references and names the server would reject', () => {
    expect(secretRefNames('${{ env.FOO }} ${{ secrets.9bad }} plain')).toEqual([])
  })
})
