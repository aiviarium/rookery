#!/bin/sh
# The session xrdp starts for a login: XFCE with a D-Bus session of its
# own, so it never meets the shared desktop's on the agent's user bus.
if [ -r /etc/profile ]; then . /etc/profile; fi
if [ -r "$HOME/.profile" ]; then . "$HOME/.profile"; fi
unset DBUS_SESSION_BUS_ADDRESS
export XDG_CURRENT_DESKTOP=XFCE XDG_SESSION_DESKTOP=xfce XDG_SESSION_TYPE=x11
# Compositing only costs bandwidth over RDP.
exec dbus-launch --exit-with-session sh -c '
xfconf-query -c xfwm4 -p /general/use_compositing -n -t bool -s false >/dev/null 2>&1 || true
exec xfce4-session'
