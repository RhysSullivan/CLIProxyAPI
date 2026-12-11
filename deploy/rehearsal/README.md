# Rehearsal of deploy-v8.1.20-rhys.1.sh

Throwaway units and files only. Everything lives under `/tmp/vpe-fx`
(`VPE_FX_BASE` changes it). Each scenario gets its own directory
`/tmp/vpe-fx/run-<name>`, its own engine unit `vpe-fx-engine-<name>` (same
`Restart=always`, `RestartSec=3` as the live unit), its own port and its own
guard `vpe-rh-guard-run-<name>`. The script refuses rehearsal mode if any of
them points at `~/.cli-proxy-api`, `vibeproxy-engine` or port 8318.

The engine is a stand-in (`standin/main.go`), built once per behaviour so
each is a distinct ELF with its own sha: `old` and `new` answer every check;
`crash` exits at start; `badreq` answers `/healthz`, `/v1/models` and
`/pool/usage` but returns 502 with a secret-shaped body to the real-request
checks; `oldslow` is `old` that waits 8 s before listening. Like the engine
(`sdk/cliproxy/service_lifecycle.go` starts the file watcher only after the
server listens), the stand-in adds its config watch 5 s after it starts
answering, and `/standin/config` reports the sha of the config it has loaded.
The candidate builds (`new`, `badreq`, `crash`; built with
`WritesServerID=1`) model v8.1.20's worst case: they write
`server: server-id:` into the config when they load it, at start and on every
reload. The real v8.1.20 does that only once it has saved the config (on a
sanitized copy of the live config it wrote nothing at start or on reload), so
the stand-in is stricter. No request reaches a provider. The stand-in ignores
other config keys, so the config scenarios prove the script's flow only; that
v8.1.20 parses the live config's keys was checked separately against a
sanitized copy.

    mkdir -p /tmp/vpe-fx/stub && cp standin/* /tmp/vpe-fx/stub/ && cd /tmp/vpe-fx/stub
    for m in old:v8.0.77-rhys.1:good:0:0 oldslow:v8.0.77-rhys.1:good:8:0 new:v8.1.20-rhys.1:good:0:1 crash:v8.1.20-rhys.1:crash:0:1 badreq:v8.1.20-rhys.1:badreq:0:1; do
      IFS=: read n v mode d w <<<"$m"; CGO_ENABLED=0 go build -trimpath -ldflags "-X main.Version=$v -X main.Mode=$mode -X main.StartDelay=$d -X main.WritesServerID=$w" -o bin-$n .; done
    cp ../../harness.sh ../../probes.sh ../../probes-only.sh ../../final-pass.sh /tmp/vpe-fx/   # from deploy/rehearsal
    /tmp/vpe-fx/final-pass.sh
    VPE_SCRIPT=<other copy of the script> /tmp/vpe-fx/probes-only.sh   # the p1/p2 probes alone

Fault hooks (rehearsal only, from `<dir>/faults`): `pause_at=` a comma list of
`swap`, `checks`, `restore` (top of every restoration), `restore-config`,
`final` (the guard's final action); a paused run waits up to 300 s, until the
harness kills its unit or deletes `<dir>/paused-<point>`. `restore_fail_once=1`
and `restore_fail_always=1` make the restart onto the old binary fail (shared by
restorations and the final action); `state_write_fails=1` makes every state
write fail. `runtime_max=` in `rehearsal.conf` shortens
RuntimeMaxSec.

## Changes from the v8.0.77-rhys.1 script

- No config edit: every live key works unchanged on v8.1.20.
- Rollback order: install the old binary, restart onto it, wait out 10 s of
  stability (the old process's config watch is up by then), then put the
  config back. The v8.0.77 script put the config back before the restart;
  with a candidate that writes its server-id on reload, that write lands
  after the restore and the old binary then runs the candidate's config
  while the state says `config_restored=yes`.
- The guard's final action starts the old binary first and puts the config
  back only if the old binary runs (never under a running candidate).

## Results (2026-12-10 PST, on agent-host-la, `final-pass.out`): 20 of 20 pass

Same scenarios and assertions as the v8.0.77 rehearsal
(`final-pass-v8.0.77.out`), with two expectations changed by the new
behaviour:

- b2 (corrupted backup, candidate crashes at start): the candidate never
  loads the config, so the config is untouched and nothing needs restoring;
  it now ends rolled back with the original config and no CONFIG RECOVERY
  INCOMPLETE note.
- f8 (restart onto the old binary always fails): the candidate keeps
  running, so the final action leaves the config to it; it ends needs-human,
  candidate running, config edited (server-id), and the RESULT line says so.

Control (`control-config-first.out`): the p1/p2 probes against a copy of
this script with the v8.0.77 order (config back before the restart). p2b
fails there: after a guard restore the old stand-in runs the candidate's
config (`config edited not original`, and its loaded config is not the
restored one) while the state says `config_restored=yes`. With this
script's order it passes.

Each row asserts the running sha, /healthz, phase, `final_check`, config,
persisted `guard_attempts` <= 3, no "attempt 4" in the log, guard timer
inactive, guard unit files gone, no secret in logs or state, no temp key files.

| Scenario | Ends with | Phase |
|---|---|---|
| a1: deploy killed during checks, guard killed in each of 3 restorations (KILL, TERM, KILL) | final action put old back, then the config; old serving, config original | needs-human, final_check=old-serving |
| a2: as a1, and the final action killed too | not repeated; candidate still running, log says so | needs-human, final_check=candidate-running |
| b1: config backup corrupted, candidate fails the real-request check | old serving; "CONFIG RECOVERY INCOMPLETE" | rolled-back, config_restored=no |
| b2: config backup corrupted, candidate crashes at start | old serving; config untouched | rolled-back |
| b3: config backup corrupted, deploy killed during checks | guard attempt 1 restores old; "CONFIG RECOVERY INCOMPLETE" | recovered, config_restored=no |
| c1: corrupted backup and guard killed in 3 restorations | final action put old back; config not restored, said so | needs-human, final_check=old-serving |
| u1: state writes fail after the deploy is killed | guard cannot count, so it makes its final action and stops: old serving, log says why | (state unwritable), guard gone |
| u2: attempt count unreadable (`guard_attempts=x`) | treated as the limit: final action, old serving, config original | needs-human, final_check=old-serving |
| r1: guard killed at the config step of attempt 1 (old binary already running) | attempt 2 finds old running, restores config | recovered, guard_attempts=2 |
| clean success; second deploy while one runs; re-run after success | new serving; refused (exit 4); "already deployed" | succeeded |
| candidate crashes at start | old serving, config original | rolled-back |
| candidate fails the real-request check | old serving, config original, no body logged | rolled-back |
| SIGKILL right after the swap / during the health checks | old serving, config original | recovered (guard) |
| rollback restart fails once | old serving, config original | recovered (guard, attempt 1) |
| RuntimeMaxSec cuts a hung deploy (SIGTERM) | old serving, config original | recovered (guard) |
| restart onto old always fails | 3 attempts + final action fail; candidate still running on its own config, log says so | needs-human, final_check=candidate-running |
| p1: state writes fail, deploy killed, guard killed while the old engine starts | guard disarmed before its final action, so it ran once; old serving; RESULT says the action may be cut off | (state unwritable), guard gone |
| p2a: candidate fails real requests, rollback in the deploy shell | old serving the restored config; picks up a later rename write and in-place write | rolled-back |
| p2b: deploy killed during checks, guard restores | same as p2a | recovered |

Not rehearsed: the user manager itself dying mid-deploy. The guard is an
enabled unit-file pair so it should come back with the manager, and the
attempt count lives in the state file, but that was not tested.

`final-pass-v8.0.77.out` and `prefix-probes-v8.0.77.out` are the v8.0.77-rhys.1
rehearsal's results, kept for reference.
