export interface DraftMention {
  uid: string
  display_name: string
}

export interface MentionQuery {
  start: number
  end: number
  query: string
}

export interface MessageMention extends DraftMention {
  offset: number
  length: number
}

/** Only a fresh @ token immediately before the caret opens member suggestions. */
export function mentionQuery(text: string, caret: number): MentionQuery | null {
  const before = text.slice(0, caret)
  const start = before.lastIndexOf('@')
  if (start < 0 || (start > 0 && !/\s/u.test(before[start - 1]!))) return null
  const query = before.slice(start + 1)
  if (/\s|@/u.test(query)) return null
  return { start, end: caret, query }
}

/** Keep each selected recipient once; @all replaces individual recipients. */
export function selectDraftMention(mentions: DraftMention[], member: DraftMention): DraftMention[] {
  if (member.uid === '0') return [member]
  const individual = mentions.filter((mention) => mention.uid !== '0')
  return individual.some((mention) => mention.uid === member.uid)
    ? individual
    : [...individual, member]
}

/** Build the message text and UTF-16 ranges only when sending. */
export function composeMentionMessage(content: string, selected: DraftMention[]): {
  text: string
  mentions: MessageMention[]
} {
  let prefix = ''
  const mentions = selected.map((member) => {
    const token = `@${member.display_name}`
    const mention = { ...member, offset: prefix.length, length: token.length }
    prefix += `${token} `
    return mention
  })
  return { text: content ? prefix + content : prefix.trimEnd(), mentions }
}
