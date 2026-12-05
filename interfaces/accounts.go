package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.accounts@1: the accounts at the identity provider Rookery
// installed, for administrators. Only a server whose identity provider
// Rookery set up serves it; with another OIDC provider people are managed
// there. Access stays Rookery's groups and grants.
func accountsDef(b *Builder) {
	state := b.Enum(128, "AccountState", "Where an account at the identity provider is. Readers treat values they don't know as inactive.",
		E(128, "active", "May sign in."),
		E(129, "inactive", "Deactivated: may not sign in."),
		E(130, "initial", "Invited, and has not set up a password yet."),
		E(131, "locked", "Locked by too many wrong passwords."))
	account := b.Struct(129, "Account", "A person or service account at the identity provider.",
		F("subject", String, "Their id there, the subject of their tokens."),
		F("name", String, "Their display name."),
		F("login", String, "How they sign in, such as ada@example.com."),
		O("email", String, "Their email address."),
		F("state", state, "Where the account is."),
		F("machine", Bool, "A service account, not a person."))
	query := b.Struct(130, "AccountQuery", "Which accounts.", pageLimit, pageAfter)
	page := b.Struct(131, "AccountPage", "A page of accounts.",
		F("accounts", List(account), "The accounts."),
		pageNext)
	invite := b.Struct(132, "Invite", "A person to add.",
		F("email", String, "Their email address, which is also how they sign in."),
		F("name", String, "Their name."),
		F("mail", Bool, "Have the provider email the invitation; it needs mail set up there. Otherwise the answer holds a link to pass on."))
	invited := b.Struct(133, "Invited", "A person added.",
		F("account", account, "Their account."),
		O("link", String, "A one-time link that sets the account up, to pass on; absent when it was mailed."))
	reset := b.Struct(134, "PasswordReset", "A password reset to start.",
		F("subject", String, "The account."),
		F("mail", Bool, "Have the provider email the link. Otherwise the answer holds it."))
	started := b.Struct(135, "ResetStarted", "A password reset started.",
		O("link", String, "A one-time link that sets a new password, to pass on; absent when it was mailed."))
	b.Service(0, "Accounts", "The accounts at the identity provider, for administrators.").
		Method(0, "list", query, page, "The provider's accounts, those who never signed in too.", manage, idem, errs(unavailable)).
		Method(1, "invite", invite, invited, "Adds a person at the provider.", manage, errs(invalid, exists, unavailable)).
		Method(2, "deactivate", String, account, "Stops an account from signing in. An administrator may not deactivate their own.", manage, idem, errs(notFound, precondition, unavailable)).
		Method(3, "reactivate", String, account, "Lets a deactivated account sign in again.", manage, idem, errs(notFound, precondition, unavailable)).
		Method(4, "remove", String, Unit, "Removes an account at the provider. An administrator may not remove their own.", manage, idem, errs(notFound, precondition, unavailable)).
		Method(5, "reset", reset, started, "Starts a password reset.", manage, errs(invalid, notFound, precondition, unavailable))
}
