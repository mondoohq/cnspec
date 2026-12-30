# MQL, the query language of cnspec

Distilled from the mql skill in the cnspec repository
(https://github.com/mondoohq/cnspec/tree/main/skills/mql).

Syntax
- A resource and its fields: asset.platform, users, packages.
- A block picks fields: `users { name uid shell }`. Ask only for the fields
  you need: big results are cut.
- Filter a list: `packages.where(name == /python/i)`. Regex with ==, never =~.
  /…/i ignores case.
- Count: `users.where(uid == 0).length`
- Assertions answer yes or no: `users.all(uid >= 0)`, `users.none(name == "admin")`,
  `users.contains(name == "root")`, `users.one(uid == 0)`. A failed assertion says
  which items failed.
- The current item: list.where(_ == /x/), list.where(_.contains("x")).
- Maps by key: `sshd.config.params["PermitRootLogin"]`.
- Empty and null: field == empty, field != empty; null means not set.
- A resource with an argument: file("/etc/passwd"), package("openssl"),
  service("sshd").

Avoid
- =~ for regex (use ==).
- platform == "ubuntu" (use asset.platform).
- Nested where: events.where(params.where(…)) (use .any inside).
- Asserting on fields that can be null: filter first,
  `users.where(shell != null).all(shell == /bash/)`.

Finding resources
- mql-schema-providers, mql-schema-overview and mql-schema-resource list
  what exists; mql-compiler checks a query before you run it and suggests
  fixes for unknown fields.
- A query that fails to compile: fix it with what the compiler says, then
  run it again. Do not answer from a query that failed.
