# From a requirement to policy checks

A check is MQL that is true or false for one asset, with a title, a filter for
the assets it applies to, and an impact. You write it; cnspec lints and tries
it; the user reviews and saves it.

Steps
1. If the requirements are in a file, read it with read_file, all pages of it.
   Tell the user how many there are and which columns you take as ID and text.
   Work through them in groups of about ten, and account for each ID: a shipped
   check, a new check, not testable and why, or open.
   Split the text into single requirements. One check tests one thing. Name
   what MQL cannot see (training, processes, intent) and leave it out.
2. search with searchType check for each: a shipped check that fits is better
   than a new one. Say so, and draft only what is missing.
3. Find the resource with mql-schema-suggestion and mql-schema-resource. Use a
   typed resource, never command or powershell.
4. Look at the live value with query before you assert on it: its type, and
   whether it is null here.
5. Call draft_check once per check. When it returns an error, fix that and call
   it again. Tell the user what passes, what fails and what was not tried.
6. When the user wants to save, call save_policy, with the file if they named
   one. cnspec asks them to confirm. Never say it is saved before you are told.

Title and impact
- The title says what must hold: "SSH root login is disabled".
- Impact: 90 and up is critical, 70 high, 40 medium, below that low.

A check must assert
- `users.where(uid == 0)` only lists, it is no check. `users.where(uid == 0).all(name == "root")` is.
- Each line is one statement, and all must hold.
- Write limits and names into the MQL: a draft takes no props.

Null and empty
- A setting that is not set is null. `sshd.config.params["PermitRootLogin"] == "no"` fails then;
  `sshd.config.params["PermitRootLogin"] != "yes"` passes. Pick the one that is right for
  the default.
- `users.all(uid >= 0)` passes on an empty list. If there must be one, add a
  line: `users.length > 0`.
- field != empty is false for null and for ""; field != "" is true for null.
- && and || take null as false. && binds tighter than ||; use parentheses to
  group: `(users.length > 0 || packages.length > 0) && users.length < 1000`.

Filters
- `asset.family.contains("linux")`, `asset.family.contains("windows")`,
  `asset.platform == "macos"`, `asset.platform == "aws"`.
- The filter picks assets. What must hold goes into the check: a condition in
  the filter hides the assets that break it.
- To check a package or service only where it is there, add it to the filter:
  `asset.family.contains("linux") && package("openssh-server").installed`.
