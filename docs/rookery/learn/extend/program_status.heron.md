# Program status {#program_status}

A program in a terminal can say whether it is idle, working, blocked on a person, done or failed. rookeryd shows that as the session's `agent` and tells watchers of each change. It refuses to type into a program that waits on a person.

rookeryd never guesses a state. It does not read the screen, time the output or look at the program's name. A program that never reports has no `agent`.

A program reports in one of two ways, and both send the same report.

| Way | Where it goes | `source` |
| --- | --- | --- |
| In the output | The program writes an OSC 7501 escape sequence, as it would to set a title | `terminal` |
| On the status socket | A process in the terminal posts to the terminal's socket. It does not touch the terminal's output | `report` |

## The report {#the_report}

The report follows the Program Status Protocol. The sequence is `ESC ] 7501 ; BODY ESC \`. The body is `key=value` pairs separated by colons:

```text
state=blocked:app=demo:kind=permission:msg=QXBwbHkgdGhlIGNoYW5nZT8=
```

| Key | Value |
| --- | --- |
| `state` | `idle`, `working`, `blocked`, `done` or `error`. `clear` removes the report |
| `kind` | `permission`, `question` or `auth`. Kept only with `blocked` |
| `app` | A short id of letters, digits and `_.+-`, at most 32 bytes |
| `title` | What the program works on, in base64, decoded at most 192 bytes |
| `msg` | What it says, in base64, decoded at most 2048 bytes |
| `progress` | 0 to 100. Kept only with `working` and `blocked` |

Text has no control characters. rookeryd skips a malformed pair. It ignores a whole report that breaks a limit, has no known state or holds bad text. The body is at most 4087 bytes.

A report with an `id` key is about a child of the program, and rookeryd ignores it. Only the program's own report counts.

## Asking whether the terminal listens {#asking_whether_the_terminal_listens}

A program asks first, with the query `ESC ] 7501 ; ? ESC \`. rookeryd answers it at once, whether or not a viewer is attached, before the answer to any query the program sends after it:

```text
ESC ] 7501 ; ? : states=idle,working,done,blocked,error : kinds=permission,question,auth ESC \
```

The answer has no spaces. A program that gets it knows that reports are read, and may change how it draws, such as leaving the state out of its window title. Without the answer it keeps the old ways.

## The status socket {#the_status_socket}

Each terminal holder serves a socket, `status.sock`, in its folder. Its file mode is 0600 and the folder is the account's alone. Every program a terminal starts gets two variables:

| Variable | Value |
| --- | --- |
| `ROOKERY_SESSION` | The terminal's id. A value the caller gave is kept |
| `ROOKERY_STATUS_SOCKET` | The path of the socket |

A hook script posts a report with HTTP over the socket:

```bash
curl -sS --unix-socket "$ROOKERY_STATUS_SOCKET" --data-binary 'state=working:app=build' \
  "http://localhost/v1/terminals/$ROOKERY_SESSION/status"
```

| Answer | Meaning |
| --- | --- |
| 204 | The report was taken, or ignored because it is about a child |
| 400 | The body is not a report. The reason is in the answer |
| 404 | The terminal does not exist |
| 405 | The method is not POST |
| 409 | The terminal's program has ended |

A holder that could not make the socket logs a warning and runs on. Its programs then have no `ROOKERY_STATUS_SOCKET`. A terminal started by an earlier build of the holder has no status socket, and reports only in its output.

## Which report shows {#which_report_shows}

A terminal keeps one report from each way. The report from the socket shows over the one from the output, since a program's hooks know more than its escape sequences do.

A report ends when:

- its source sends `state=clear`
- the terminal's foreground process group changes, because the program left or another took over
- the terminal's program ends

When a kept terminal starts its shell in place of the program, the program has ended and its reports go.

`since` is when the state last changed, not when the last report came. A report that changes only the message or the progress leaves it.

## The session's agent {#the_sessions_agent}

`Session.agent` has these fields, from the report:

| Field | From |
| --- | --- |
| `state` | `state` |
| `blockedOn` | `kind` |
| `message` | `msg` |
| `title` | `title`, else the terminal's |
| `app`, `progress` | The same keys |
| `since` | When the state last changed |
| `source` | `terminal` or `report` |

 A watcher hears of each change as a session event with the change `status`.

| Method | Effect |
| --- | --- |
| `Terminals.send` | Refuses a program that is blocked, with the kind it waits on, unless `force` is set |
| `Terminals.interrupt` | Presses `key`, `esc` or `ctrl+c`. Without it, `esc` for a program that reports its status, else `ctrl+c` |
