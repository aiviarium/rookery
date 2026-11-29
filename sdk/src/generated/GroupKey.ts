import type { GroupBucket } from "./GroupBucket";

export type GroupKey = string | { field: string, by: GroupBucket, };
