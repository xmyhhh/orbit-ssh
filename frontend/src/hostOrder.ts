export type HostDropPlacement = "before" | "after";

export function reorderHosts<T extends { id: string }>(
  items: T[],
  sourceId: string,
  targetId: string,
  placement: HostDropPlacement = "before",
): T[] {
  if (sourceId === targetId || !sourceId || !targetId) return items;
  const source = items.find((item) => item.id === sourceId);
  if (!source || !items.some((item) => item.id === targetId)) return items;

  const withoutSource = items.filter((item) => item.id !== sourceId);
  const targetIndex = withoutSource.findIndex((item) => item.id === targetId);
  if (targetIndex < 0) return items;
  const insertionIndex = targetIndex + (placement === "after" ? 1 : 0);
  return [
    ...withoutSource.slice(0, insertionIndex),
    source,
    ...withoutSource.slice(insertionIndex),
  ];
}
