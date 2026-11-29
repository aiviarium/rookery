"""Writes content/docs/(guide)/reference/cli.mdx from the rookery program's own help.

    go build -o /tmp/rookery ./rookery/cmd/rookery     # from the repository root
    python3 docs/scripts/cli-reference.py /tmp/rookery > "docs/content/docs/(guide)/reference/cli.mdx"

The command table comes from rookery/cli/cli.go, and each command's flags from
`rookery COMMAND --help`.
"""
import pathlib, re, subprocess, sys

R = sys.argv[1]
root = pathlib.Path(__file__).resolve().parents[2]
src = (root / 'rookery' / 'cli' / 'cli.go').read_text()
cmds = re.findall(r'\{"([a-z ]+)", "((?:[^"\\]|\\.)*)", "((?:[^"\\]|\\.)*)",', src)
# Dummy positionals so the flag set is reached.
dummy = {
 'host invite': ['x'], 'host add': ['x', 'y'], 'host status': ['x'], 'apply': ['x'], 'host apply': ['x'],
 'profile show': ['x'], 'profile set': ['x'], 'provisioner show': ['x'], 'provisioner set': ['x'],
 'machine delete': ['x'], 'machine logs': ['x'], 'machine seed': ['x'], 'plugin install': ['x', 'y'],
 'plugin uninstall': ['x'], 'plugin source add': ['git', 'x'], 'run': ['x', 'y'], 'exec': ['x'],
 'session': ['list', 'x'], 'file': ['put', 'x'], 'logs': ['x'],
}
groups = [
 ('Signing in', ['login', 'logout']),
 ('Hosts', ['host list', 'host invite', 'host add', 'host join', 'host status']),
 ('Profiles and applying', ['apply', 'host apply', 'rollout', 'profile show', 'profile set', 'profile features', 'job watch']),
 ('Provisioners and machines', [c[0] for c in cmds if c[0].startswith('provisioner') or c[0].startswith('machine')]),
 ('Plugins and webhooks', [c[0] for c in cmds if c[0].startswith('plugin') or c[0].startswith('webhook')]),
 ('On a host, through the hub', ['action list', 'run', 'exec', 'session', 'file', 'unit', 'logs']),
 ('The mesh', [c[0] for c in cmds if c[0].startswith('mesh')]),
 ('Installer media', [c[0] for c in cmds if c[0].startswith('media')]),
 ('The server', ['server install', 'server firewall', 'server status', 'server doctor']),
 ('Services the units run', ['hub', 'serve', 'hostd', 'box']),
 ('Other', ['version']),
]
extra = {
 'box': 'rookery box status\nrookery box actions\nrookery box run ACTION [NAME=VALUE...]\nrookery box exec -- COMMAND...\nrookery box publish TOPIC TEXT [--keep]\nrookery box listen [TOPIC]\nrookery box services',
 'unit': 'rookery unit list HOST\nrookery unit show HOST UNIT\nrookery unit start|stop|restart|reload|enable|disable HOST UNIT',
 'file': 'rookery file put HOST LOCAL REMOTE [--overwrite]\nrookery file get HOST REMOTE LOCAL\nrookery file ls HOST PATH\nrookery file rm HOST PATH [--recursive]',
 'session': 'rookery session list HOST\nrookery session open HOST [--terminal] [--as ACCOUNT] [--title T] [COMMAND...]\nrookery session attach HOST ID [--read-only]\nrookery session screen HOST ID [--ansi]\nrookery session write HOST ID [TEXT|-]\nrookery session output HOST ID\nrookery session close HOST ID',
 'server firewall': 'rookery server firewall confirm\nrookery server firewall revert',
}
info = {c[0]: (c[1].replace('\\"', '"'), c[2].replace('\\"', '"')) for c in cmds}
seen = set(x for _, l in groups for x in l)
missing = [c for c in info if c not in seen]
assert not missing, missing
def flags(name):
    if name in ('box', 'hub', 'serve', 'mesh daemon', 'version', 'logout', 'media installer prepare', 'media installer stage', 'media enrol', 'server firewall', 'server doctor', 'unit', 'machine exec', 'machine start', 'machine stop', 'action list', 'job watch', 'provisioner check', 'provisioner remove', 'plugin enable', 'plugin disable', 'plugin source accept', 'plugin source remove', 'plugin source check', 'webhook list', 'webhook secret', 'profile features'):
        pass
    args = name.split() + dummy.get(name, []) + ['--help']
    try:
        out = subprocess.run([R] + args, capture_output=True, text=True, timeout=10, env={'HOME': '/nonexistent', 'PATH': '/usr/bin:/bin'})
    except subprocess.TimeoutExpired:
        return []
    text = out.stdout + out.stderr
    if 'Usage of' not in text:
        return []
    res = []
    lines = text.splitlines()
    i = 0
    while i < len(lines):
        m = re.match(r'^  -(\S+)(?: (.*))?$', lines[i])
        if m:
            flag = m.group(1)
            typ = m.group(2) or ''
            desc = lines[i+1].strip() if i+1 < len(lines) and lines[i+1].startswith('    \t') else ''
            if desc: i += 1
            # Go's flag package takes a back-quoted word of the usage as the value's name.
            if typ and typ not in ('string', 'int', 'uint', 'duration', 'value'):
                desc = desc.replace(typ, '`' + typ + '`', 1)
                typ = 'string'
            res.append((flag, typ, desc))
        i += 1
    return res
def esc(s):
    return s.replace('|', '\\|').replace('<', '&lt;').replace('{', '&#123;')
out = []
out.append('''---
title: Command line
description: Every rookery command with its arguments and flags, as the program's own help gives them.
icon: SquareTerminal
---

{/* Written by docs/scripts/cli-reference.py from `rookery COMMAND --help`. Run it again when a command changes. */}

`rookery help` lists the commands, and `rookery COMMAND --help` prints a command's flags. A flag takes one dash or two, and comes after the command's words. HOST is a host's name, or its node name `host.<id>`.
''')
for title, names in groups:
    out.append(f'\n## {title}\n')
    for n in names:
        a, s = info[n]
        out.append(f'\n### `rookery {n}`\n\n{s[0].upper() + s[1:]}.\n')
        usage = extra.get(n) or f'rookery {n} {a}'.rstrip()
        out.append(f'\n```text\n{usage}\n```\n')
        fl = flags(n)
        if fl:
            out.append('\n| Flag | Meaning |\n| --- | --- |\n')
            for f, t, d in fl:
                v = {'string': ' VALUE', 'int': ' N', 'uint': ' N', 'duration': ' DURATION', 'value': ' VALUE'}.get(t, '')
                out.append(f'| `--{f}{v}` | {esc(d)} |\n')
print(''.join(out), end='')
