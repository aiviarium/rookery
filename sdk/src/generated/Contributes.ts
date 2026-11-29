import type { AdminPageContribution } from "./AdminPageContribution";
import type { BlockContribution } from "./BlockContribution";
import type { CollectionContribution } from "./CollectionContribution";
import type { CommandContribution } from "./CommandContribution";
import type { ComposerContribution } from "./ComposerContribution";
import type { ConnectionTypeContribution } from "./ConnectionTypeContribution";
import type { ContextContribution } from "./ContextContribution";
import type { EntityTypeContribution } from "./EntityTypeContribution";
import type { JobContribution } from "./JobContribution";
import type { KeybindingContribution } from "./KeybindingContribution";
import type { NavContribution } from "./NavContribution";
import type { RouteContribution } from "./RouteContribution";
import type { RpcContribution } from "./RpcContribution";
import type { ScheduleContribution } from "./ScheduleContribution";
import type { SettingContribution } from "./SettingContribution";
import type { SpaceKindContribution } from "./SpaceKindContribution";
import type { TopicContribution } from "./TopicContribution";
import type { ViewContribution } from "./ViewContribution";
import type { WebhookContribution } from "./WebhookContribution";
import type { WidgetContribution } from "./WidgetContribution";

export type Contributes = { commands: Array<CommandContribution>, keybindings: Array<KeybindingContribution>, views: Array<ViewContribution>, nav: Array<NavContribution>, 
/**
 * Pages in the shell's Admin area, for admins only.
 */
adminPages: Array<AdminPageContribution>, 
/**
 * URLs of the plugin's views, inside its namespace (or under a context's prefix).
 */
routes: Array<RouteContribution>, 
/**
 * Contexts the plugin defines: a route prefix with one parameter that views can be bound to.
 */
contexts: Array<ContextContribution>, settings: Array<SettingContribution>, 
/**
 * Contributions to other plugins' extension points, keyed by point id.
 */
extensions: Record<string, unknown[]>, collections: Array<CollectionContribution>, entityTypes: Array<EntityTypeContribution>, spaceKinds: Array<SpaceKindContribution>, tools: unknown[], jobs: Array<JobContribution>, 
/**
 * Methods for the client half; declared when an app service handles them.
 */
rpc: Array<RpcContribution>, topics: Array<TopicContribution>, schedules: Array<ScheduleContribution>, webhooks: Array<WebhookContribution>, connectionTypes: Array<ConnectionTypeContribution>, widgets: Array<WidgetContribution>, composer: Array<ComposerContribution>, blocks: Array<BlockContribution>, hostFeatures?: unknown[], provisioners?: unknown[], shell?: { entry: string }, };
