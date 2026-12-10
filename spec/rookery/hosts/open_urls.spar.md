# Browser sign-ins {#open_urls}

A program on a host opens browser pages, sign-ins among them. Nobody watches the
shared desktop most of the day, so rookeryd sees each URL such a program asks
for and either opens it on the desktop as before or sends it to the user.

<rule id="open_handler" refs="system.host_daemon">
<must>install `rookery-open.desktop`, which runs `box open %u`, as the agent's handler for `http` and `https`, making it the agent's default for both in `~agent/.config/mimeapps.list` only where the user has not chosen another handler, and export `BROWSER="box open"` in the agent's environment, so `xdg-open`, `$BROWSER` and `org.freedesktop.portal.OpenURI` through xdg-desktop-portal-gtk reach it; a program that starts Chrome directly does not</must>
</rule>

<rule id="open_rules" refs="system.host_daemon">
<must>read the role's `openRules` setting as a list of `{match, to}`, where `match` is a regular expression and `to` is `desktop` or `user`, the first match winning, write it to `/etc/rookery/open-rules.json`, and reread that file when it changes; where the file is absent or no rule matches, send a URL to the user when it matches any of `(?i)/oauth2?/`, `(?i)/authorize`, `(?i)/device`, `(?i)/login/device`, `(?i)[?&](redirect_uri|redirect_url)=`, `^https://accounts\.google\.com/`, `^https://github\.com/login`, `^https://login\.microsoftonline\.com/`, `^https://(console\.)?anthropic\.com/.*(login|oauth)` or `^https://auth\.openai\.com/`, and open the others on the desktop</must>
<rationale>a sign-in needs the user's own account, a second factor or a loopback callback, which the desktop cannot finish alone</rationale>
</rule>

<rule id="open_forward" refs="system.host_daemon">
<must>record a URL it sends to the user with a number, the URL, the program and process that asked when known, the account, the time and the port of a loopback callback in the URL's `redirect_uri`, `redirect_url` or `callback` query parameter, so a client can open a tunnel back to the host with `Network.connect`; keep the last 50 such requests, forget one older than an hour and one dismissed, and answer `Urls.pending` with those pending, `Urls.watch` with them and then each new one until the call ends, and `Urls.dismiss` by forgetting one</must>
</rule>

<rule id="open_local_only" refs="system.host_daemon">
<must>refuse `Urls.open` to a caller that is not on the host's own socket, and answer `Urls.pending`, `Urls.watch` and `Urls.dismiss` to a hub caller with `use` on the host and to a local caller</must>
</rule>

<rule id="open_box" refs="system.command_line">
<must>ask rookeryd to route a URL when `box open URL` is given it, with box's parent's program name and process, and `box open --user URL` to send it to the user whatever the rules say; on `desktop` open it in `google-chrome` when present, else `firefox`, through `/usr/local/bin/agent-env` when present and detached, with `ROOKERY_BOX_OPEN` set; where neither is installed, or `ROOKERY_BOX_OPEN` is already set, say on the error output that there is no desktop browser to open the URL and exit 1, never falling back to `xdg-open`, which would run `box open` again; and on `user` say on the error output that the sign-in went to the user with its request number and exit 0</must>
</rule>

<rule id="open_fallback" refs="system.command_line">
<must>open the URL on the desktop with a warning that rookeryd could not be reached, when `box open` cannot reach it</must>
</rule>
