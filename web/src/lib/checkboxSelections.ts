// Matches the existing runtime's CSV checkbox contract, including quoted commas.
export function checkboxAnswers(value: string, options: string[]): string[] {
  if (options.includes(value)) return [value]
  const selected: string[] = []
  let item = '', quoted = false
  for (let i = 0; i < value.length; i++) {
    const ch = value[i]
    if (ch === '"') {
      if (quoted && value[i + 1] === '"') { item += '"'; i++ }
      else quoted = !quoted
    } else if (ch === ',' && !quoted) { selected.push(item.trim()); item = '' }
    else item += ch
  }
  if (item.trim()) selected.push(item.trim())
  return selected
}

export function checkboxValue(labels: string[]): string {
  if (labels.length === 1) return labels[0]
  return labels.map(label => /[",\n]/.test(label) ? '"' + label.replaceAll('"', '""') + '"' : label).join(',')
}
