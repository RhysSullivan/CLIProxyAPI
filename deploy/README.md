# Deploying this fork

Deploy only from the `rhys-v8.1.21` branch. Merge a change into it before
building: a build from a feature branch, or from any other branch, silently
drops whatever that branch lacks. `main` only mirrors upstream.

When the fork moves to a new upstream version and a new `rhys-v*` branch
becomes the deploy branch, check that it contains everything on this one, then
update this file.

Each release has its own guarded script here, `deploy-<version>.sh`. Its header
says how to run it and how it rolls back. Copy the newest one for the next
release and pin the running and new versions and checksums. `rehearsal/` tests
the scripts against a stand-in.

This repository is public. Commit no credentials, account details or private
addresses.
