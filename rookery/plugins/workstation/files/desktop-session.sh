#!/usr/bin/env bash
set -euo pipefail
umask 077
rookery-init-vnc
mkdir -p "$XDG_RUNTIME_DIR"
touch "$XAUTHORITY"
xauth -f "$XAUTHORITY" add "$DISPLAY" . "$(python3 -c 'import secrets; print(secrets.token_hex(16))')"
pids=()
cleanup() { trap - EXIT TERM INT; for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done; wait || true; }
trap cleanup EXIT TERM INT
# Unless CPU rendering is forced, let the virtual display render on the host's
# GPU (DRI3). gpu-select.sh chooses the node; without a usable GPU the display
# stays unaccelerated and Mesa falls back to its software drivers by itself.
gpu=()
if [[ ${ROOKERY_SOFTWARE_RENDERING:-0} != 1 ]]; then
  source /usr/local/bin/rookery-gpu-select
  rookery_gpu_select
  if [[ -n $ROOKERY_GPU_NODE ]]; then
    gpu=(-rendernode "$ROOKERY_GPU_NODE")
    printf 'node=%s\npci=%s\ndriver=%s\n' "$ROOKERY_GPU_NODE" "$ROOKERY_GPU_PCI" "$ROOKERY_GPU_DRIVER" >"$XDG_RUNTIME_DIR/rookery-gpu"
  else
    rm -f "$XDG_RUNTIME_DIR/rookery-gpu"
  fi
fi
Xtigervnc "$DISPLAY" -geometry "$ROOKERY_GEOMETRY" -depth 24 -dpi 96 "${gpu[@]}" \
  -localhost=1 -rfbport 5901 -SecurityTypes VncAuth \
  -PasswordFile "$HOME/.config/tigervnc/passwd" -auth "$XAUTHORITY" \
  -AlwaysShared -AcceptSetDesktopSize=1 -MaxDisconnectionTime=0 -MaxIdleTime=0 \
  -nolisten tcp &
pids+=("$!")
rookery-wait-display
xset s off
xset -dpms || true
dbus-update-activation-environment DISPLAY XAUTHORITY XDG_RUNTIME_DIR
# Accessibility on, so box desktop's tree sees the applications the session starts.
export GTK_MODULES=gail:atk-bridge ACCESSIBILITY_ENABLED=1 QT_ACCESSIBILITY=1
gsettings set org.gnome.desktop.interface toolkit-accessibility true || true
# Chrome and Electron build their accessibility tree when the bus says it is wanted.
busctl --user set-property org.a11y.Bus /org/a11y/bus org.a11y.Status IsEnabled b true || true
dbus-update-activation-environment GTK_MODULES ACCESSIBILITY_ENABLED QT_ACCESSIBILITY
# Sound: every program plays into one null sink, and its monitor is what a
# recording reads. PipeWire may not be up yet; box desktop then says so.
if ! pactl list short sinks 2>/dev/null | grep -qE '^[0-9]+[[:space:]]+rookery[[:space:]]'; then
  pactl load-module module-null-sink sink_name=rookery sink_properties=device.description=Rookery >/dev/null || true
fi
pactl set-default-sink rookery >/dev/null || true
if [[ ${ROOKERY_SOFTWARE_RENDERING:-0} == 1 ]]; then
  dbus-update-activation-environment LIBGL_ALWAYS_SOFTWARE GALLIUM_DRIVER __GLX_VENDOR_LIBRARY_NAME VK_DRIVER_FILES
elif [[ -n ${DRI_PRIME:-} ]]; then
  dbus-update-activation-environment DRI_PRIME
  if [[ -n ${__NV_PRIME_RENDER_OFFLOAD:-} ]]; then
    dbus-update-activation-environment __NV_PRIME_RENDER_OFFLOAD __GLX_VENDOR_LIBRARY_NAME
  fi
fi
xfconf-query -c xfwm4 -p /general/use_compositing -n -t bool -s false
xfconf-query -c xfce4-session -p /general/SaveOnExit -n -t bool -s false
xfce4-session &
pids+=("$!")
# Window policy: act on the windows that open, by /etc/rookery/window-rules.d
# and /etc/rookery/window-rules.json. It reports to rookeryd, which may not
# be reachable yet or at all; a watcher that ends is retried and never ends
# the desktop.
(
  while :; do
    box desktop watch-windows || true
    sleep 5
  done
) &
wait -n "${pids[@]}"
# Exit unexpectedly if either the display or session terminates; systemd restarts it.
exit 1
