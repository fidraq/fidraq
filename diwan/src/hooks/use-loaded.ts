import { notFound } from "@tanstack/react-router"
import { useQuery, type QueryKey, type UseQueryOptions } from "@tanstack/react-query"
import { isNotFound } from "@/core/errors"

export function useLoaded<T, K extends QueryKey>(options: UseQueryOptions<T, Error, T, K>, placeholder: () => T, extra?: Partial<UseQueryOptions<T, Error, T, K>>) {
  const query = useQuery({ ...options, ...extra })
  if (query.data === undefined) {
    if (isNotFound(query.error)) throw notFound()
    if (query.error) throw query.error
    return { data: placeholder(), loading: true, updatedAt: query.dataUpdatedAt }
  }
  return { data: query.data, loading: false, updatedAt: query.dataUpdatedAt }
}
