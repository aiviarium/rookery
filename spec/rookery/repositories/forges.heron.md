# Code hosts {#forges}

Each host serves `rookery.forges` as `host.<id>.forges`: the code hosts its agent account is
signed in to through their official CLIs, their repositories, and cloning into the agent's file
roots.

<rule id="forge_accounts" refs="system.host_daemon">
<must>list the code hosts the agent account is signed in to through each installed CLI (GitHub's gh, GitLab's glab, Gitea's and Forgejo's tea), with the host name and login, without reading or returning their tokens</must>
</rule>

<rule id="forge_repositories" refs="system.host_daemon">
<must>list a signed-in code host's repositories through its CLI, newest activity first, at most 1000, filtered by owner and a search text, with each one's owner, name, description, visibility, default branch and clone and web addresses</must>
</rule>

<rule id="forge_owners" refs="system.host_daemon">
<must>list the login and the organisations or groups a signed-in code host account belongs to</must>
</rule>

<rule id="forge_clone" refs="system.host_daemon">
<must>clone a repository by an https, ssh or scp-style address into a new or empty folder inside the agent's file roots as the agent, with its credentials and no prompts, streaming git's progress, and refuse any other address form</must>
</rule>

<rule id="forge_credentials_stay" refs="system.host_daemon">
<must>leave every code host credential with its CLI on the host: sign-in happens through the feature's sign-in action or its secrets, never through config, the hub or this facet</must>
</rule>

<rule id="rookery_forges_forges_methods" refs="system.host_daemon">
<must>offer each `Forges` method of `rookery.forges` as its declaration gives it: `accounts` at `use` lists the signed-in hosts of each installed CLI with the host name, login and CLI, as `forge_accounts` says; `owners` at `use` answers the login and the organisations or groups a signed-in code host account belongs to, as `forge_owners` says; `repositories` at `use` lists a signed-in code host's repositories, newest activity first, at most 1000, filtered by owner and a search text, each with its owner, name, description, visibility, default branch and clone and web addresses, as `forge_repositories` says; `clone` at `use` clones a repository by an https, ssh or scp-style address into a new or empty folder inside the agent's file roots as the agent, with its credentials and no prompts, streaming git's progress, and refuses any other address form, as `forge_clone` says</must>
</rule>
