
/**
 * One line of a job's output. On the stream of `jobs.follow` each is a JSON line, and the last
 * line is a [`JobEnd`].
 */
export type LogItem = { seq: number, at: string, attempt: number, level: string, text: string, data: unknown, };
