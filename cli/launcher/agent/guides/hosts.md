# Questions about a host

Run these with query.

All systems
- Who can log in: `users.where(hasLoginShell) { name shell }`
- Users with uid 0: `users.where(uid == 0) { name }`
- Is a package installed: `packages.where(name == /zoom/i) { name version }`
  An empty list means it is not installed.
- Listening ports: `ports.listening { port protocol address }`
- Running services: `services.where(running) { name }`
- OS and version: `asset { platform version arch }`
- SSH root login: `sshd.config.params["PermitRootLogin"]`
  null: not set, so sshd's default applies (prohibit-password).
- File permissions: `file("/etc/passwd").permissions { string }`
- Loaded kernel modules: `kernel.modules.where(loaded).length`

macOS
- Firewall: `macos.firewall { enabled stealthEnabled blockAllIncoming }`
- FileVault: `macos.filevault { enabled status }`
- Pending updates: `macos.softwareupdate.updates`; an empty list means up to date.
- Gatekeeper and SIP: `macos.gatekeeper.enabled`, `macos.sip.enabled`

Linux
- Kernel settings: `kernel.parameters["net.ipv4.ip_forward"]`
- Sudoers file: `file("/etc/sudoers").exists` (reading it needs root)
- Password policy: `file("/etc/login.defs").content.lines.where(_ == /^PASS_MAX_DAYS/)`
- Enabled services: `services.where(enabled) { name running }`

Windows
- Firewall profiles: `windows.firewall.profiles { name enabled }`
- Installed updates: `windows.hotfixes { hotfixId installedOn }`
- Local administrators: `groups.where(name == "Administrators") { members { name } }`
- Security settings: `windows.security.products { name }`

Reading the result
- The result starts with a summary line ("Summary: 3 users · name, shell"),
  then the JSON.
- Answer from it: name the items, say what it means, and show the MQL you
  ran. If it failed or was cut, say so; never fill gaps from memory.
