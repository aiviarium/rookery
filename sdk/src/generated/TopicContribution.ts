import type { TopicRetention } from "./TopicRetention";

/**
 * A durable topic; messages can commit with a collection batch.
 */
export type TopicContribution = { id: string, retention: TopicRetention, public: boolean, schema?: Record<string, unknown>, };
