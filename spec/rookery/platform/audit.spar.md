# Audit {#audit}

Rookery records what people and plugins did to its resources, so an administrator can say
who changed what and when.

<rule id="rookery_audit_audit_methods" refs="system.server">
<must>offer each `Audit` method of `rookery.audit` as its declaration gives it: `follow` at `manage` answers entries as they are recorded, until the caller ends the call; `list` at `manage` answers entries of the record, newest first; `record` at `use` records something the caller did, and answers its seq</must>
</rule>

<rule id="host_changes_audited" refs="system.server">
<must>record in the audit log, under the host's resource and with its name, each host invited, updated, applied and removed and each profile saved</must>
</rule>
