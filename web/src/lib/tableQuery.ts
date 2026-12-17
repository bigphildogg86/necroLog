export interface TableQuery {
  filter: string
  sort?: string
  direction?: 'asc' | 'desc'
}

export function tableParams(query?: TableQuery): Record<string, string> {
  const filter = query?.filter.trim()
  return {
    ...(filter ? { filter } : {}),
    ...(query?.sort ? { sort: query.sort, direction: query.direction ?? 'asc' } : {}),
  }
}
