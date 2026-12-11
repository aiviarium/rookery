# Third-party notices

Rookery's code assets bundle three libraries, unmodified. Each file in `rookery/hostassets/generated` starts with the licence texts of what it bundles, and the notices in the libraries' own files stay. `rookery/hostassets/cmd/gen` pins the exact versions and checks each tarball against its integrity.

## noVNC

The desktop of a host's facet bundles noVNC 1.7.0, its core library and the pako library it vendors.

- Source: <https://github.com/novnc/noVNC/tree/v1.7.0>, in the npm package `@novnc/novnc` 1.7.0 (`novnc-1.7.0.tgz`).
- Licence: the core library is under the MPL-2.0, Copyright (C) 2022 The noVNC authors, and some of its files hold the notices of their own authors. The vendored pako is MIT, Copyright (C) 2014-2016 by Vitaly Puzrin.
- Rookery changes none of the files. They are bundled as they are, and the source of each is at the address above.

## xterm.js

The terminal of a host's facet bundles `@xterm/xterm` 6.0.0 and `@xterm/addon-fit` 0.11.0.

- Source: <https://github.com/xtermjs/xterm.js>.
- Licence: MIT. xterm is Copyright (c) 2017-2019 The xterm.js authors, 2014-2016 SourceLair Private Company and 2012-2013 Christopher Jeffrey. The fit addon is Copyright (c) 2019 The xterm.js authors.
