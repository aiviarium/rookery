package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.schedules@1: schedules that start jobs, by cron expression or at
// a fixed interval. A schedule belongs to its owner's namespace and starts
// jobs of kinds a worker of that namespace takes.
func schedulesDef(b *Builder) {
	scheduleId := b.Alias(128, "ScheduleId", "A schedule's id, a UUIDv7.", UUID)
	cron := b.Struct(129, "Cron", "A cron expression.",
		F("expr", String, "Five fields: minute, hour, day of month, month, day of week."),
		O("timezone", String, "The IANA time zone it is read in. UTC by default."))
	when := b.Union(130, "When", "When a schedule fires.",
		V("cron", cron, "By a cron expression."),
		V("every", Uint, "Every this many seconds, from when it was made."))
	missed := b.Enum(131, "Missed", "What happens to firings missed while Rookery was down.",
		E(128, "skip", "They are dropped."),
		E(129, "once", "One job is started for all of them."),
		E(130, "all", "A job is started for each, up to 100."))
	spec := b.Struct(132, "JobSpec", "The job a schedule starts.",
		F("kind", String, "Its kind."),
		F("params", ValueMap, "Its parameters."),
		O("subject", Uri, "What it works on."),
		O("maxAttempts", Uint, "How many attempts it gets."))
	info := b.Struct(133, "ScheduleInfo", "A schedule.",
		F("id", scheduleId, "Its id."),
		F("name", String, "Its name, unique in its namespace."),
		F("namespace", String, "Its namespace."),
		F("when", when, "When it fires."),
		F("missed", missed, "What happens to missed firings."),
		F("job", spec, "The job it starts."),
		F("enabled", Bool, "Whether it fires."),
		O("nextAt", Time, "When it fires next."),
		O("lastAt", Time, "When it last fired."),
		O("lastJob", JobId, "The job it started last."),
		F("createdBy", Principal, "Who made it."))
	query := b.Struct(134, "ScheduleQuery", "Which schedules.",
		O("namespace", String, "Only this namespace's."))
	create := b.Struct(135, "CreateSchedule", "A schedule to make.",
		F("name", String, "Its name."),
		F("when", when, "When it fires."),
		O("missed", missed, "What happens to missed firings. skip by default."),
		F("job", spec, "The job it starts."),
		O("enabled", Bool, "Whether it fires. Yes by default."))
	update := b.Struct(136, "UpdateSchedule", "Changes to a schedule. Absent fields stay.",
		F("id", scheduleId, "The schedule."),
		O("when", when, "When it fires."),
		O("missed", missed, "What happens to missed firings."),
		O("job", spec, "The job it starts."),
		O("enabled", Bool, "Whether it fires."))
	b.Service(0, "Schedules", "Schedules.").
		Method(0, "list", query, List(info), "The schedules the caller may see.", idem).
		Method(1, "get", scheduleId, info, "One schedule, with when it fires next.", idem, errs(notFound)).
		Method(2, "create", create, info, "Makes a schedule in the caller's namespace.", errs(invalid, exists, denied)).
		Method(3, "update", update, info, "Changes a schedule.", errs(notFound, invalid, denied)).
		Method(4, "remove", scheduleId, Unit, "Removes a schedule. Jobs it started go on.", idem, errs(denied)).
		Method(5, "fire", scheduleId, JobRef, "Starts the schedule's job now, out of turn.", errs(notFound, denied))
}
