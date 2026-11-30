#!/bin/sh
# rookery-rdp-credential USER: the remote desktop's password for USER.
# It is made here, on the host, never in an image or a repository: random,
# in USER's ~/.config/rookery/remote-desktop (0600), as username= and
# password= lines, which Rookery hands to those with use on the host.
# xrdp checks it through pam_pwdfile against the hash in
# /etc/xrdp/rookery.passwd (root, 0600), so USER's account itself keeps
# no password. Everything in USER's home is
# done as USER. It prints "changed" when it wrote something.
set -eu
user=$1
home=$(getent passwd "$user" | cut -d: -f6)
file=$home/.config/rookery/remote-desktop
hashes=/etc/xrdp/rookery.passwd
sums=/etc/xrdp/rookery.passwd.sha256
as_user() { runuser -u "$user" -- "$@"; }
changed=
if ! as_user grep -q '^password=.' "$file" 2>/dev/null; then
  as_user mkdir -p "$home/.config/rookery"
  as_user chmod 0700 "$home/.config/rookery"
  # 24 characters from 62: about 143 bits.
  pw=$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24)
  as_user sh -c 'umask 077; cat > "$1.new" && mv "$1.new" "$1"' sh "$file" <<EOF
username=$user
password=$pw
EOF
  changed=1
fi
pw=$(as_user sed -n 's/^password=//p' "$file" | head -n 1)
sum=$(printf '%s' "$pw" | sha256sum | cut -d' ' -f1)
if [ "$(cat "$sums" 2>/dev/null)" != "$sum" ] || ! [ -s "$hashes" ]; then
  hash=$(printf '%s\n' "$pw" | openssl passwd -6 -stdin)
  (umask 077; printf '%s:%s\n' "$user" "$hash" > "$hashes.new" && mv "$hashes.new" "$hashes")
  (umask 077; printf '%s\n' "$sum" > "$sums")
  changed=1
fi
if [ -n "$changed" ]; then echo changed; fi
