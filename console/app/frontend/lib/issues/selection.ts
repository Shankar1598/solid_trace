export function toggleOne(ticked: number[], id: number): number[] {
  return ticked.includes(id) ? ticked.filter(t => t !== id) : [...ticked, id]
}

export function toggleAll(ticked: number[], page: number[]): number[] {
  return allTicked(ticked, page) === true ? [] : page
}

export function allTicked(ticked: number[], page: number[]): boolean | 'some' {
  const count = page.filter(id => ticked.includes(id)).length
  if (count === 0) return false
  return count === page.length ? true : 'some'
}
