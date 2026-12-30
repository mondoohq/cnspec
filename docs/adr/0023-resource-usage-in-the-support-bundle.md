# 0023. The support bundle records where a scan's CPU and memory went

- **Status:** Proposed
- **Date:** 2026-12-17
- **Deciders:** @AdamVB
- **Consulted / Informed:** cnspec support bundle owners; owners of the provider runtime in mql

## Context

Two of the most common reports about a scan are "it took too long" and "the
host's CPU went to 80% while it ran". Answering either means knowing, for the
time of the scan:

- how busy the host was;
- how much of that was cnspec and everything it started;
- which of those processes, and which work in them;
- which other processes were busy at the same time.

What cnspec records today does not cover that:

- ADR-0004's resource telemetry samples the cnspec process alone, and only
  uploads its numbers.
- A provider is a separate process, and the os provider starts further
  processes for its commands. On Windows, most of those are PowerShell,
  short-lived, and easy to miss in a sampled view.
- Native Windows reads are answered by system services such as LSA, the
  service control manager and WMI. That CPU is billed to `lsass.exe`,
  `services.exe` or `WmiPrvSE.exe`, not to cnspec.
- `--collect-support-bundle` collects logs, dumps and versions, but no
  resource data.

The data has to come from a production host without changing the scan,
alerting endpoint protection or failing when part of it is unavailable.

## Decision

`--collect-support-bundle` also records resource use. The collection is
built in `internal/supportbundle` and `internal/procstats`.

1. **A sampler** writes one line a second to `resources.jsonl`. Each line
   holds:
   - the host's CPU and memory;
   - cnspec, each provider process and every process started under them, the
     latter attributed to the provider they run under;
   - on Windows, the system processes that answer native reads: `lsass.exe`,
     `services.exe`, `WmiPrvSE.exe`, `MsMpEng.exe`, `TrustedInstaller.exe`,
     `TiWorker.exe`, and the `svchost.exe` hosting WMI or Windows Update;
   - every fifth line, the ten busiest other processes.

   Percentages are of the whole host, the way Task Manager and most
   monitoring show them.

2. **The operating system's total for the whole tree, where one exists.**
   - **Windows:** a Job Object holding cnspec, and through it every process
     it starts, including the commands the os provider already runs in jobs
     of their own. The job sets no limits and no kill-on-close; only
     `JOB_OBJECT_LIMIT_BREAKAWAY_OK` is set, so a process that asks to break
     away still can. It is created only on Windows 8 and Server 2012 and
     later, where jobs nest: on older versions, the os provider's own command
     jobs could not be assigned, and its commands would fail. Providers
     already running when the bundle starts are added to the job by PID.
   - **Linux:** cnspec's cgroup v2, when it is the cnspec service's own unit
     or the root. A login session or a shared slice is reported as shared,
     and not used.

   The summary uses this total. It says how much of it the sampled processes
   do not explain: processes that started and exited between samples.

3. **Process data per platform:**
   - **Windows:** one `NtQuerySystemInformation(SystemProcessInformation)`
     call per sample reads every process's CPU, memory, parent and name,
     without opening a handle to any process.
   - **Linux:** `/proc`. A process's reaped-children CPU counts its finished
     commands in full.
   - **macOS:** gopsutil, which reads libproc. Calls that start `ps` are
     avoided.

4. **What happened inside the processes:**
   - **`providers-diagnostics.json`:** the counters every provider process
     reports over the mql `Diagnostics` RPC (ADR-202612171249 in mql). For
     the os provider, these are each command it ran, each native Windows
     read, and each fallback to PowerShell.
   - **Query timings:** the 25 slowest queries.
   - **`debug/server-features.json`:** the features the server turned on,
     including the one that selects native Windows reads.
   - **`manifest.json`:** `MONDOO_WINDOWS_NATIVE`, `MONDOO_FEATURES`,
     `GOMAXPROCS` and `GOMEMLIMIT`.
   - **`debug/<asset>/scan-stats.json`:** the statistics the scan uploads for
     the asset. These exist when results are stored through the scan
     database.

5. **`resources-summary.json`** puts all of it together and ends in
   findings: sentences that answer the questions above. One line is printed
   next to the bundle path, for example:

   > resource usage: cnspec and its processes used 3.6 CPU-seconds (22% of
   > host busy CPU; host CPU averaged 65%, peaked at 76%), peak memory
   > 336.6 MiB

6. **`--collect-extended-support-bundle`** adds the collection that costs the
   scan something, and implies `--collect-support-bundle`:
   - CPU and heap profiles of cnspec and of every provider process, in
     `profiles/`, with a `README.txt` on reading them. Samples taken during a
     command or native read carry the pprof label `mql.work` naming it.
     `providers-diagnostics.json` breaks each CPU profile down by that label
     and by samples taken in a system call, and the summary adds a finding
     per profile. On Windows, where the profiler samples threads that wait in
     system calls, the finding compares the profile's seconds of samples with
     the process's measured CPU and names what it was waiting for;
   - a heap reading logged after every query (`MEM_DEBUG`), which stops the
     world each time.

   The manifest records that the bundle was extended.

7. **The bundle is finalized after a fatal log line is written, not
   before.** Before this change, a fatal error closed `debug.log` before the
   line explaining the error reached it.

8. **`debug.log` holds what provider processes print.** The bundle asks every
   provider to log at the bundle's level (debug, or trace if that was asked
   for) through the `Diagnostics` RPC, and receives every line a provider
   writes to stderr through the mql `SetProviderOutput` hook. Each line is
   written as

   ```
   2026-12-17T14:17:20.944555+01:00 [provider os 14.72.0 pid=63603] DBG local> run command uname -s
   ```

   with terminal color codes removed. A header at the top of the file says
   what the prefix means. The terminal gets a provider's debug and trace
   lines only if the log level the user asked for would show them, as before
   the bundle raised the provider's level. Debug lines on the terminal cost
   the provider time: go-plugin writes each line from the goroutine that
   reads the provider's output pipe, and while that write blocks, the
   provider blocks once the pipe is full. In a Windows test with standard
   error redirected to a file, cnspec's CPU profile held 1.7 s of samples
   blocked in those writes when the terminal still got the lines, and none
   once they went to `debug.log` only. Provider lines carry no time of their own, so the
   time is when cnspec read the line. cnspec's own lines in the file are
   stamped the same way, at write time with microseconds, so the two sources
   interleave in order; the time in a zerolog event is whole seconds. The
   provider PID matches `resources.jsonl` and `providers-diagnostics.json`.

## Security implications

- The new resource files carry process names, service names, PIDs and
  numbers, never command lines. Command counters are named by program and,
  for PowerShell, by cmdlet and WMI class. In one extended Windows test
  bundle, the resource files were searched for `-EncodedCommand`,
  `-NoProfile` and user and Windows paths, with no match.
- `debug.log` does carry command lines now. Provider debug output includes
  every command the os provider runs, with its arguments: the commands in the
  policies, which the bundle already holds in `resolved_mql_bundle.mql.yaml`,
  and commands built from what the provider finds on the host, such as
  package names, file paths and service names. PowerShell scripts appear as
  their `-EncodedCommand` base64. The same lines are what a user sees with
  `--log-level debug`. The bundle stays on the user's disk until they send
  it. The mql ADR records what a search of provider debug logging for
  credential names found.
- On Windows, no handle is opened to any process. A tool that opens
  `lsass.exe` is a classic credential-theft signal that endpoint protection
  alerts on, and a protected process refuses the request anyway. A
  process-table query is how Task Manager reads the same numbers.
- The Job Object grants nothing and limits nothing. Closing it at exit kills
  nothing. On Windows, a process cannot leave a job. Once cnspec exits, the
  job lives on only while a process it started is still running, and goes
  with that process.
- Profiles exist only in extended bundles. They hold function names,
  allocation sites and sizes, not memory contents.

## Performance implications

Measured on 2 vCPU hosts. Interleaved runs of the same scan, with cnspec
built from `main` and from this change, medians of the CPU used by the
scan's whole process tree:

| Host | Main, no bundle | Main + bundle | This change + bundle | Runs |
|---|---|---|---|---|
| Debian 12 | 2.68 CPU-s | 3.28 CPU-s | 3.39 CPU-s | 5 each |
| Windows Server 2025, native reads | 12.52 CPU-s | 12.86 CPU-s | 13.23 CPU-s | 3 each |

The Debian runs predate provider output in `debug.log`; the Windows runs
include it.

- **Cost over the existing bundle:** about 0.1 CPU-seconds per scan on
  Debian and 0.4 on Windows. On Windows, all three runs of this change
  (13.06 to 13.28) were above all three of `main` (12.81 to 13.05), so the
  difference is likely real, but six bundle runs of one build spread from
  12.67 to 13.50 across two batches on the same host. The existing bundle,
  which writes about 10 MB of dumps and compresses them, accounts for most
  of the rest.
- **Extended bundles:** 0.2 to 0.6 CPU-seconds more than plain ones on
  Windows (4 runs, three batches), and up to 2 s more wall time.
- **Wall time:** unchanged for plain bundles: a median of 19.1 s for both
  builds on Windows.
- **Scan results:** identical in every run. That is 160 checks on Debian
  across 35 runs, and on Windows 147 checks across 22 runs on one host and
  148 across the 7 runs compared on a second, with native reads both on and
  off.
- **Sampler cost:** it times itself, and the summary reports it: 0.01 to 0.03
  CPU-seconds per scan in these runs. It doubles its interval when a sample
  averages over 50 ms. After an hour it samples every 5 s.
- **File size:** about 1.4 KB a second on Windows, or 5 MB for the first
  hour and 1 MB an hour after that. On Windows, the plain bundle grew by
  31 KB compressed (837 to 868 KB), most of it the provider's lines in
  `debug.log`; an extended one adds about 175 KB of profiles.
- **Flags off:** none of this runs: no sampler, no job, no counters, no
  provider log level change. Medians were 2.70 against 2.68 CPU-seconds on
  Debian and 12.14 against 12.52 on Windows, built against two revisions of
  mql.

## Consequences

### Positive

The bundle answers the 80% question in its findings. In a test on Debian,
it showed all of the following:

- The host averaged 65%.
- cnspec's whole tree accounted for 22% of the busy CPU, almost all of it in
  one command run by the os provider.
- An unrelated process accounted for 10 CPU-seconds, and its rate before
  the scan showed it had already been busy.

On Windows it names the PowerShell scripts that cost the most, such as
`powershell/get-item` (7 runs, 2.6 s) and `powershell/get-hotfix`. It also
shows whether LSA, WMI, Defender or the servicing stack got busier while
cnspec ran.

### Negative

- **Short-lived processes:** sampled per-process numbers miss processes
  shorter than the interval. On Windows, that was half of a scan's CPU. The
  job or cgroup total includes them, and the summary states the difference;
  the provider's command counters say what they were. macOS has no total.
- **Baseline:** a process's baseline is its CPU in cnspec's first seconds.
  A scan can start inside that window, which makes the baseline higher, so
  the comparison understates cnspec's effect rather than overstating it. A
  cleaner baseline would delay the scan.
- **Attribution to system processes:** inferred from timing, not measured.
  The summary says "likely".
- **Older providers:** a provider built before the RPC reports no counters,
  and the bundle names it.
- **Windows CPU profiles:** they count threads blocked in system calls (see
  the mql ADR). The `mql.work` label and the profile finding name what a
  provider waited for. Waits outside counted work, such as a WMI call that is
  not counted, still read as CPU in the profile, and only the comparison with
  the measured CPU shows it.
- **Larger `debug.log`:** provider debug output adds two lines per command
  the os provider runs.

### Follow-up

- `MONDOO_WINDOWS_NATIVE=0` cannot turn native reads off when the server has
  turned them on, because the feature and the variable are ORed.

## Alternatives considered

- **gopsutil on every platform.** On Windows it opens a handle to each
  process it reads, `lsass.exe` included. That is an endpoint protection
  signal, and protected processes deny it. It is used on macOS only, where
  it reads libproc without starting processes.
- **ETW kernel process tracing.** It is exact for short-lived processes, but
  it needs a trace session, which is a global, administrator-only resource
  that other tools on the host compete for. Its event volume would cost more
  than the scan.
- **Windows performance counters (PDH).** Process instances are named
  `svchost#12`, which renumber as processes exit. Each query is slower than
  one process-table read.
- **Starting providers inside the job.** go-plugin starts them, and the
  provider for the connection runs before the bundle exists. Adding a
  running provider by PID loses only the CPU it used before the bundle
  started.
- **Provider output in its own file per provider.** Lines in one file, in the
  order they arrived, show which provider call a cnspec log line was waiting
  for; separate files lose that order unless a reader merges them by time.
- **Heap logging per query in every bundle.** Each reading stops the world,
  which is a cost a support bundle should not add to the scan it is meant to
  explain.

## References

- ADR-0004, `docs/adr/0004-scan-memory-telemetry.md`
- mql ADR-202612171249: provider diagnostics
  ([mondoohq/mql#14191](https://github.com/mondoohq/mql/pull/14191))
- `internal/supportbundle/resources.go`, `resources_summary.go`, `collect.go`,
  `profiles.go`, `debuglog.go`
- `internal/procstats/`
