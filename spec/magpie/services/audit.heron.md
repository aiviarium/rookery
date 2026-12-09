# Audit {#audit}

Magpie keeps an append-only record of the changes that need one, so a space or an
administrator can say who changed what and when.

<rule id="magpie_audit_audit_methods" refs="system.server">
<must>offer each `Audit` method of `magpie.audit` as its declaration gives it: `follow` at `manage` answers entries as they are recorded, until the caller ends the call; `list` at `manage` answers entries of the record, newest first; `record` at `use` records something the caller did, and answers its seq</must>
</rule>
