# Security policy

## Supported versions

argos is pre-release. Security fixes are made on the `main` branch and
included in the next release; only the latest release is supported.

## Reporting a vulnerability

Please **do not open a public issue** for security problems. Instead,
report them privately through GitHub's
[private vulnerability reporting](https://github.com/timzifer/argos/security/advisories/new).

Include a description of the problem, the affected version or commit, the
operating system, and steps that reproduce it. You can expect an initial
response within a week. Once a fix is available, the advisory is published
with credit to the reporter unless you prefer to stay anonymous.

## Scope

argos only observes system notifications; it does not change system state.
Relevant issues include, for example:

* memory corruption or crashes in the cgo-free bindings (Objective-C
  runtime calls on macOS, Win32 calls on Windows);
* a lock or unlock that is reported wrongly or not at all in a way a
  program could rely on for security decisions, such as hiding sensitive
  data while the session is locked;
* unbounded resource use triggered by other processes, for example through
  notifications or D-Bus signals they send.

Notifications that other processes of the same user can post (distributed
notifications on macOS, session bus signals on Linux) are not authenticated
by the operating system; argos cannot tell them apart from genuine ones.
