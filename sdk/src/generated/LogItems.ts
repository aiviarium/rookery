import type { JobState } from "./JobState";
import type { LogItem } from "./LogItem";

export type LogItems = { items: Array<LogItem>, state: JobState, };
