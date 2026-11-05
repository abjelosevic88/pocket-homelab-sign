// What came back from sending or reminding: one line per person.
type EmailResult = { recipient_id: number; sent: boolean; error: string }
type Person = { id: number; email: string }

/** Emails that really failed — not the note about the sender themselves, who signs in the app. */
export function emailProblems(emails: EmailResult[] | undefined, people: Person[], myEmail: string): EmailResult[] {
  const me = myEmail.toLowerCase()
  const mine = new Set(people.filter(p => p.email.toLowerCase() === me).map(p => p.id))
  return (emails || []).filter(e => !e.sent && e.error && !mine.has(e.recipient_id))
}

export function emailsSent(emails: EmailResult[] | undefined): number {
  return (emails || []).filter(e => e.sent).length
}
