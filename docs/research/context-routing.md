# Context representation routing

[Adoption decision matrix](../architecture/context-router.md)

This page collects the measurements behind the context router: which
representations of tool output were tried, what they cost in tokens, and why
some shipped and others did not. For the decision matrix, see
[Adoption decision matrix](../architecture/context-router.md).

On `main`, the opt-in router (`--router` / `HC_ROUTER=1`) offers five
`OPT_IN_READY` codecs: `codec/v1/table-schema`, `codec/v1/search-grouped`,
`codec/v1/mixed-tests`, `codec/v1/path-prefix` and
`codec/v1/diagnostics-columnar`. Experimental representations
(`exp/stack-codecs`, `exp/terse-micro`, `exp/unpinned-codecs`) live on
exclusive local branches, and rejected ones (`diagnostics-delta` /
`compiler-delta`, bare `short_l0`) were removed. The sections below keep the
full historical measurements behind those decisions.

When the hooks and relay persist a view, they verify it by replaying the
codec. Existing decisions keep their original compactor family. The
experimental stack views have versioned disk kinds,
`codec/v1/stack-frame-ranges` and `codec/v1/stack-offset-exceptions`.
Explicit projections pin their kind, so reading a decision does not call the
candidate selector. A new write with an unknown reserved codec version falls
back to literal. A persisted transformed view with an unknown version fails
verification, and earlier builds cannot replay newly tagged views. No
production hook or relay selects the versioned codecs yet.

`hc-hooks facts`, `search`, `around` and `show` give the agent a local
recovery path: start from a description of the artifact, find exact matches,
look at the neighborhood, and fetch the original bytes if needed. The
evidence index is built in memory over each verified original, and an
artifact eligible for projection is capped at 1 MiB. Scanning on demand means
no persistent index, no migration and no second copy of tool output.
Diagnostics, paths and symbols are candidate lines picked by heuristics, but
literal and RE2 queries scan the whole artifact, including content those
heuristics miss. Evidence retrieval is available through both local CLIs.
The skills MCP server can expose a read-only evidence tool for an explicitly
configured workspace; its default catalog is unchanged.

## Reproduce

The baseline was built from the worktree whose storage changes are in commit
`46576d0`. It passed the Go race suite, 16 Python tests, four dry-run
long-session scenarios, and the Codex proxy and transport smokes against
loopback fixtures. The local hooks benchmark used five repetitions per case
and recovered the original exactly in 27/27 compacted cases and 4/4 literal
controls. Across compacted cases, 221,952 original bytes became 80,211
presented bytes. The new build matched the baseline byte and exact-recovery
results in all 31 cases, and the median of case p50s was 4.36 ms before and
4.31 ms after.

```sh
go test -race ./...
go vet ./...
python3 -m unittest discover -s tests
go build -o /tmp/hc-router/ ./cmd/...
python3 tests/hooks_bench.py /tmp/hc-router/hc-hooks
python3 tests/codex_proxy_smoke.py /tmp/hc-router/hc-proxy
python3 tests/codex_transport_smoke.py

python3 -m venv /tmp/hc-router/tokenizer
/tmp/hc-router/tokenizer/bin/pip install tiktoken==0.12.0
/tmp/hc-router/tokenizer/bin/python tests/router_eval.py /tmp/hc-router/hc-hooks > /tmp/hc-router/results.json
```

## Artifact lookup

The original reference lookup loaded every workspace session to build a list,
then reopened sessions to find the matching artifact. It now stops at the
first verified match and opens each visited session once. The on-disk format
and workspace checks are the same as in the previous recovery path.

```sh
go test ./internal/adapters/storage/fs -run '^$' -bench '^BenchmarkFindByRef$' -benchtime=300ms -count=3
```

The fixture contains 24 sessions with roughly 108 KiB of original output
each and verifies the bytes and session ID in every timed lookup. Medians
of three runs on an AMD Ryzen 7 5700X show 16.67 → 0.80 ms and
12.70 → 0.67 MB allocated for a reference in the first session, and
31.79 → 14.52 ms and 24.16 → 12.18 MB for the last session. These are local
in-process measurements. References late in the walk still require reading
the preceding sessions.

## Recovery experiment

A failed suite has 10,000 passing entries. Only the passing entry at line 7821
contains the requested identifier. The current fold preserves the actual test
failure and hides that passing line inside a range of 9,998 lines. The fixture
checks the literal, the failure, exact original recovery and exact returned
neighborhoods. The script supplies the query and never reruns Cargo.

| Arm | Initial text tokens | Recovery response tokens | Recovery command tokens | Total measured text tokens | Recovery p50/p95/p99 ms |
| --- | ---: | ---: | ---: | ---: | --- |
| Native | 100,023 | 0 | 0 | 100,023 | — |
| Current HC, full recovery | 93 | 100,023 | 19 | 100,135 | 13.38 / 14.20 / 14.30 |
| Current HC, annotated range | 93 | 99,981 | 26 | 100,100 | 13.53 / 14.72 / 14.77 |
| HC with literal search | 93 | 34 | 24 | 151 | 13.35 / 14.07 / 14.26 |
| HC with one context line per side | 93 | 56 | 28 | 177 | 13.40 / 14.17 / 14.31 |

These are one local run with 20 recovery repetitions and GPT-5's
`o200k_base` text encoding. There was one recovery per compacted arm and
zero for native. The state used 301,284 bytes across files. Retrieval reduced
what was returned, with similar local latency across the four methods. The
scripted success assertion measures availability of evidence given a known
query. Agent query discovery, task solve rate, provider input/output framing,
cache reads/writes, retries and billed cost remain unmeasured.

An additional search instruction cost 28 tokens in a separate run of the
needle fixture. Switching one recovery from the annotated range to a literal
search would save 99,949 response and command tokens in that run. Under a
one-recovery scenario, the break-even probability of the instruction causing
that switch is roughly 0.028% per observation. This is a sensitivity result
for this fixture. The experiment did not measure how often the instruction
would cause that switch.

The long-session harness also has a four-turn scenario with two neighboring
decoys. The final task describes a case in prose without its line number or
exact identifier. In the local fixture preflight, searching the broader term
`refresh_session` returned two rows. The scripted checker selected the cold-cache
case, recovered its exact identifier and duration, and confirmed one Cargo run.
The original used 6,037 text tokens. The fold and the two search hits used
about 91 and 67 tokens respectively, plus the search command. This preflight
supplies the partial query. Model performance at generating it remains unmeasured.

The same preflight checks that the opt-in MCP tool returns the same
67-token result, refuses a reference from a different workspace and is
unavailable in the default catalog. Its compact JSON tool definition used
204 local text tokens. This is a catalog size measurement. Provider
framing, cache reuse and tool discovery by the model remain unmeasured.

## Codec experiment

The test harness considers the original, the current fold and candidates
whose format provides a specific invariant. JSON minification preserves the
lexical stream, including key order, duplicate keys, numeric spelling and
escapes. The repeat-range codec only groups the exact Cargo build-lock line,
retains its text and occurrence interval, and copies other lines. The terse
and micro-language codecs accept a single strictly matched English test
summary, preserving both decimal lexemes. Their output is experimental.
The micro-language requires an explicit opt-in at candidate generation.
Its complete vocabulary in version 1 is `T+<decimal>` for tests passed
and `T-<decimal>` for tests failed.

| Fixture | Literal tokens | Current fold tokens | Experimental tokens before recovery |
| --- | ---: | ---: | --- |
| Cargo build lock | 1,233 | 94 | 78 repeat-range |
| Uniform issue JSON | 4,982 | 2,613 | 2,606 minified |
| Uniform PR JSON | 2,402 | 917 | 1,387 minified |
| Test summary | 14 | 14 | 34 terse and 58 micro-language, including its 27-token dictionary |

The summary candidates lose even before recovery. Keep them experimental.
The PR case illustrates why a structural codec must compete with the current
fold. A seven-token gain on the issue fixture is too small to infer a cost
benefit. The harness emits token IDs for the summary experiment and discloses
its tokenizer. It can compare supported model encodings with `--model`.
The on-disk codec is selected by the existing rules. Experimental selection
requires a structurally verified candidate, approval by codec kind, a usable
cost estimate, and sufficient savings over literal. The selector accounts for
the recovery pointer as part of the text, dictionary and expected recovery
costs. A shorter representation that increases text tokens loses.

### Selection with recovery and cache costs

The harness feeds the local tokenizer counts into the Go selector. It
charges recovery as a probability times the tokens in a full `show`
command and original, with a separate cache adjustment in uncached input
token equivalents. A candidate must save at least one equivalent token in
these experiments. The existing fold remains a measured comparator.
Experimental kinds qualify for the simulated selection only when their
structural check passes.

| Fixture | Cold, no recovery | Cold, always recover original | Literal read at 10% of cold price |
| --- | --- | --- | --- |
| Cargo build lock | Repeat ranges, 78 | Literal, 1,233 | Repeat ranges, 78 |
| Compiler, five-digit lines | Columnar, 1,769 | Literal, 2,592 | Literal, 259.2 |
| Compiler, seven-digit lines | Delta, 1,785 | Literal, 2,688 | Literal, 268.8 |
| Test summary | Literal, 14 | Literal, 14 | Literal, 1.4 |

A synthetic 90% dictionary discount also leaves the test summary literal,
even under a model of only 10% full recoveries. These prices and
probabilities are sensitivity inputs. The report contains measured text
tokens and modeled cost, without attributing cache hits or prices to an
actual provider. The production selector stays on the existing path until
the experiment can estimate recovery, prefix reuse and task quality from
observations.

### Consecutive compiler diagnostics

Two candidates share the exact file path as a header and retain every column
and diagnostic message. The columnar view keeps absolute line numbers.
The delta view uses explicit `+N` offsets for nondecreasing lines. A
backward jump prints its absolute line number. The parser accepts complete
LF-terminated records from a single file. Mixed paths, additional stack
frames, control characters and noncanonical coordinates do not qualify.

| 96 diagnostics in one file | Literal tokens | Current fold | Columnar | Delta |
| --- | ---: | ---: | ---: | ---: |
| Five-digit line numbers | 2,592 | 1,777 | 1,769 | 1,784 |
| Seven-digit line numbers | 2,688 | 1,873 | 1,865 | 1,785 |

Both measurements include the recovery annotation and use local
`o200k_base` tokenization. At five digits the delta uses 217 fewer bytes
than the columnar view but costs 15 more tokens. At seven digits, each
small offset costs fewer tokens than its absolute number, so the repeated
savings cover the instruction. These are synthetic bounds on where the
representation might pay off. Both codecs remain experimental until agent
interpretation and total cost are measured.

### Repeated stack frames

The stack candidate recognizes the function and location lines of a Go
panic or fatal error. It replaces a contiguous run of identical frames with
the first exact frame and its occurrence count and range. Changes to
arguments, path, line number or offset end the run. Other lines are
copied verbatim. The regression fixture checks the panic message, a frame
that differs by one offset, and the goroutine creation frame.

With 500 identical frames, local text counts were 7,509 tokens for the
literal, 642 for the current fold and 63 for the stack candidate, including
its recovery pointer. A separate trace with 96 different offsets produced
only the literal at 1,869 tokens. In the sensitivity model, requiring full
recovery every time made the literal win even on the repeated-frame trace.
This experiment does not establish whether an agent will need to recover
the repeated frames, and has no effect on production selection.

### Dependency installation logs

The version-run candidate groups adjacent records with the same install
phase and exact version. It retains package names in order, including
duplicates. Different versions, source paths and diagnostics stay literal
when they do not match a group.

| Fixture | Literal | Current fold | Version runs |
| --- | ---: | ---: | ---: |
| 250 packages, same version | 2,759 tokens, 250 names | 99 tokens, 4 names | 1,050 tokens, 250 names |
| 96 packages, different versions | 1,265 tokens, 96 names | 111 tokens, 5 names | No candidate |

Name counts measure unique fixture package names visible in the initial
view. The current fold's omitted names remain recoverable from the saved
artifact. The table explains why a lower initial token count is insufficient
to select a representation for tasks that depend on package identity.
The experimental codec still requires agent-level validation before
production use.

### Capacity-based observation masking

The experimental planner takes a context limit and a reserve for the next
request. It leaves history byte-identical when it fits. Under pressure it
tries the newest eligible observations outside the protected recent turns,
preserving the longest unchanged prefix. The caller supplies measured marker
costs only for observations approved for masking with verified originals.
Unknown counts, invalid references and insufficient savings keep the
history as-is. An infeasible plan reports that the request still needs
native compaction. The planner does not initiate a client operation.

| Reserve in a 3,804-token capacity | Adaptive masked turns | Unchanged prefix tokens | Fits |
| --- | ---: | ---: | --- |
| 80 | 0 | 3,644 | Yes |
| 300 | 1 | 1,223 | Yes |
| 3,500 | 0 | 3,644 | No |

The synthetic history had 3,644 measured text tokens. In all three cases
the prior 70%/40% epoch policy masked three observations, including a
warning that was outside the eligible set for the adaptive policy. The
capacity-based planner retained that warning, the recent turns and the
full history when it could not reach the requested reserve. The unchanged
prefix measures text stability, which is necessary for prefix cache reuse.
It does not measure a provider cache hit or predict a production reserve.

## Local model comprehension

The matched trials in `tests/router_model_eval.py` use the Go-generated
representations, the same question for each arm and exact-answer grading.
A CPU run on Qwen2.5-0.5B-Instruct Q4_K_M used ChatML, temperature zero,
seed 42 and four threads. Counts come from the local inference runtime
and include the question, chat template and any dictionary.

| Task | Literal result | Experimental result |
| --- | --- | --- |
| Absolute line of a compiler warning | Correct, 282 input tokens | Columnar correct at 282. Delta returned column `9` instead of line `10120` at 276. |
| Failed counts in two summaries | 2/2, 47 tokens each | Terse 2/2 at 77 each. Micro-language 2/2 at 101 each. |
| Exact dependency version | Returned `2.1.3` without the required prefix at 131 | Returned the other package's version `9.2.4` at 130 |
| Frame offset | Returned line `14` instead of offset `0x29` at 599 | Same error at 142 |

The delta saving did not survive the correctness check on this model.
Both failing literal controls are listed so a literal-side failure is not
mistaken for a codec-induced regression. These are comprehension probes on one small
quantized model, with no recovery tools available in the prompts. They
cannot establish production quality, recovery behavior or solve rate.

Install the optional local dependency in an isolated environment and use the
[official Qwen GGUF](https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF/blob/main/qwen2.5-0.5b-instruct-q4_k_m.gguf)
with SHA-256 `74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db`.

```sh
python3.12 -m venv /tmp/hc-model-eval
/tmp/hc-model-eval/bin/pip install llama-cpp-python==0.3.16
/tmp/hc-model-eval/bin/python tests/router_model_eval.py /path/to/qwen2.5-0.5b-instruct-q4_k_m.gguf
```

### Query discovery with a local model

`tests/router_recovery_model_eval.py` uses the same unknown-identifier
fixture as the long-session harness. It checks the final task in isolation
across three seeded artifacts. Native sees the original. The search arm
sees the real hook fold and may issue up to two `SEARCH <substring>`
requests. A guided arm separates query generation from answering and
constrains the first response to that search syntax. The harness runs
only the scoped `hc-hooks search` command and returns the matching
evidence. The model must supply the substring itself. The report records
queries, match counts, exact-answer success, model calls, recovery calls,
reruns and measured tokens across all model turns.

```sh
go build -o /tmp/hc-hooks ./cmd/hc-hooks
/tmp/hc-model-eval/bin/python tests/router_recovery_model_eval.py \
  /path/to/qwen2.5-0.5b-instruct-q4_k_m.gguf /tmp/hc-hooks
```

With the small local Qwen model, strict task success was 0/3 in each arm.
Native used 7,356–7,357 total tokens per trial and gave incorrect answers.
The optional search arm used 270–273 tokens and generated answers without
searching. The guided arm used 528 tokens per trial and produced a valid
search command every time. All three searches used an unrelated numeric
string and returned zero matches. Neither recovered-data availability nor
valid tool syntax guaranteed successful query discovery. These results
give no basis for claiming an efficiency improvement on solved tasks.

### Ranked evidence from the task question

The query-view arms send the task description directly to
`hc-hooks search --related`. They do not supply the package, test
identifier, answer or line number. The ranker splits code identifiers into
words, normalizes a simple English `-ing` ending and downweights common
matches. It returns original ranges as evidence. The same mode is available
through relay recovery and the opt-in MCP tool.

The required test ranked first in all three fixtures. Qwen emitted the
correct test identifier in all three responses with either the JSON
ranges or only their exact text. Both views still scored 0/3 on the strict
task. The model prefixed identifiers with `test` and gave incorrect
durations. JSON-range trials used 358–361 total tokens and text-only
trials used 296–299. Removing range metadata reduced the input but
did not repair the duration extraction. The Codex loopback smoke
also verifies ranked MCP retrieval against exact original bytes.

### Comparing model sizes

The same harness also reports the needle's rank independently from the
model's response. It checks exact identifier and integer duration
separately, and counts strict successes per 1,000 tokens over all attempts.
A correct field in a fenced response can help diagnose behavior while
the strict task still requires a bare JSON object. The fixture's expected
identifier, duration and line number are used only by the grader.

We repeated the three fixture seeds on CPU with the
[official Qwen2.5-1.5B Q4_K_M GGUF](https://huggingface.co/Qwen/Qwen2.5-1.5B-Instruct-GGUF/blob/dd26da4/qwen2.5-1.5b-instruct-q4_k_m.gguf),
SHA-256 `6a1a2eb6d15622bf3c96857206351ba97e1af16c30d7a74ee38970e434e9407e`.
The run used four generation threads and eight batch threads.

| 1.5B arm, three fixture seeds | Needle ranked first | Exact identifier | Exact duration | Strict passes | Total tokens |
| --- | ---: | ---: | ---: | ---: | ---: |
| Native | — | 0/3 | 2/3 | 0/3 | 22,063 |
| Ranked JSON ranges | 3/3 | 0/3 | 0/3 | 0/3 | 1,060 |
| Ranked exact lines | 3/3 | 0/3 | 3/3 | 0/3 | 882 |
| Ranked lines with schema-constrained output | 3/3 | 0/3 | 3/3 | 0/3 | 959 |

The model read the duration correctly from the text-only evidence but
omitted the namespace and returned fenced JSON. A separate probe enforced
bare JSON and the generic `namespace::identifier` pattern, with no
answer strings in the schema. It returned syntactically valid identifiers
by inventing a namespace. Good retrieval therefore does not show that either model can finish the
task on this fixture.

### Choosing evidence before copying values

The `hypercompact-query-choice` arm lets the model choose a labeled exact
line or abstain. A fixture-specific parser then copies the complete
identifier and extracts the duration from the selected line. The model
does not generate either value. The parser has no access to the expected
answer. The ranker still uses the original task question.

Using Qwen2.5-1.5B, three display rotations of each of three fixtures
gave 6/9 strict passes in 1,927 tokens across all attempts, or 3.11
passes per 1,000 tokens. The correct row was selected every time when
shown first or second and never when shown third. Each third-place
miss chose the warm-cache decoy. The exact line was ranked first by
retrieval in all nine runs before the display rotation.

```sh
for offset in 0 1 2; do
  /tmp/hc-model-eval/bin/python tests/router_recovery_model_eval.py \
    /path/to/qwen2.5-1.5b-instruct-q4_k_m.gguf /tmp/hc-hooks \
    --arms hypercompact-query-choice --choice-offset "$offset"
done
```

This compares nine display trials on three underlying fixtures. The
previous free-form trials used one display per fixture. The parser is a
benchmark component scoped to the fixture's passing Cargo lines. The
position failures prevent treating this method as a reliable production
fallback.

In a paired rerun, choosing among three rows scored 6/9 in 1,921
tokens. Comparing the first two rows, then the winner against the
third, scored 9/9 in 3,532 tokens. That buys reliability at the cost of
efficiency, from 3.12 to 2.55 exact passes per 1,000 model
tokens. Both arms used the same three seeded artifacts and three
display rotations. Add `hypercompact-query-pairwise` to the command
above to rerun the paired comparison.

A deterministic control, `hypercompact-query-top1`, applied the same
parser directly to the first ranked row. It scored 3/3 on the underlying
fixtures with zero model calls. This control measures the fixture-specific
ranker and parser only. It does not establish that taking the first hit
is safe when the ranker is wrong or a task requires several records.

## Research and activation gates

- Text-only with closed APIs. Structural views, exact
  retrieval, and observation masking can operate on API-visible text.
  Observation masking motivates retaining an exact pointer when earlier
  results leave the working context. ContextBench motivates measuring whether
  agents find relevant evidence as well as solve tasks.
  [Observation masking](https://arxiv.org/abs/2508.21433) · [ContextBench](https://arxiv.org/abs/2602.05892)
- Auxiliary model with text output. LLMLingua and LongLLMLingua use a
  compressor model. LLMLingua-2 uses an encoder trained for token
  classification. Selective Context ranks lexical units by self-information.
  Perception Compressor uses model scoring and query information without
  training for compression. Their outputs can be sent to a closed target
  model, but dropping tokens is insufficient for Hypercompact's evidence
  guarantees. Prioritize deterministic query retrieval in tool logs before
  adding auxiliary inference.
  [LLMLingua](https://arxiv.org/abs/2310.05736) · [LongLLMLingua](https://arxiv.org/abs/2310.06839) · [LLMLingua-2](https://arxiv.org/abs/2403.12968) · [Selective Context](https://arxiv.org/abs/2310.06201) · [Perception Compressor](https://aclanthology.org/2025.findings-naacl.229/)
- Access to model internals. Gist Tokens and AutoCompressors require
  adapted model behavior. ICAE and 500xCompressor use learned compact
  representations that must be passed as model-side vectors or cache state.
  SnapKV modifies inference-time KV state. None of these representations
  can be passed as ordinary text to the closed Responses API.
  [Gist Tokens](https://arxiv.org/abs/2304.08467) · [AutoCompressors](https://arxiv.org/abs/2305.14788) · [ICAE](https://arxiv.org/abs/2307.06945) · [500xCompressor](https://arxiv.org/abs/2408.03094) · [SnapKV](https://arxiv.org/abs/2404.14469)
- Long-session validation. Compare the current hooks, Caveman, retrieval,
  progressive views and individual codecs under the same replay and model
  settings. Include unknown-query tasks, later revisits and interrupted tool
  groups. Compare marker overhead against the marginal cost of recovery.
  Measure pressure against remaining budget and the next tool group. Use
  observed cached and uncached input separately and keep dictionaries stable
  in any experiment that changes prompt framing. A local state hit is separate
  from provider prefix reuse. The local results provide no activation
  thresholds for context pressure or cache behavior.
  [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) · [Provider prefix caching](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged)

## Adversarial retrieval when the correct row ranks second

The optional `--adversarial` fixture replaces the warm-cache decoy with a
name that includes more query terms and explicitly says `not_cold`.
The target's original line, identifier and expected duration are unchanged.
The lexical ranker placed the target second on all three seeds.

| Qwen2.5-1.5B arm | Strict passes | Total model tokens |
| --- | ---: | ---: |
| Deterministic first hit | 0/3 | 0 |
| Choice among three | 1/3 | 654 |
| Pairwise choice | 2/3 | 1,190 |

Reproduce with `tests/router_recovery_model_eval.py --adversarial --arms
hypercompact-query-top1 hypercompact-query-choice hypercompact-query-pairwise`,
using the same local model and hooks binary as above. The fixture tests one
failure mode of lexical ranking. It does not establish general error rates.
The either-or model choices remain experimental.

## Two-record evidence and neighborhood retrieval

The local model benchmark's `--multiline` fixture separates the exact
case identifier and duration into consecutive passing records. Both
are hidden by the existing fold. The fixture uses synthetic passing
rows to carry the timing record and varies the duration by seed.
Compare full output, three ranked matching lines, and the same three
hits with one original line on each side. Recovered overlapping lines
are sent once in original order. The query is supplied by the harness
and stays fixed across the two retrieval arms. Success requires exact
JSON fields and a single Cargo execution.

```sh
/path/to/local-model/bin/python tests/router_recovery_model_eval.py \
  /path/to/qwen2.5-1.5b-instruct-q4_k_m.gguf /tmp/hc-hooks --multiline
```

The first-hit neighborhood is also tested with a constrained JSON
schema and an explicit instruction to copy the namespace. On three
standard seeds with Qwen2.5-1.5B Q4_K_M, all three neighborhoods
contained the timing record. The target ranked first on each seed.

| Retrieval arm | Strict passes | Exact durations | Model tokens | Evidence tokens |
| --- | ---: | ---: | ---: | ---: |
| Full output | 0/3 | 2/3 | 22,089 | 0 |
| Full output, constrained answer | 0/3 | 3/3 | 22,105 | 0 |
| Three matching lines | 0/3 | 0/3 | 889 | 136 |
| Three hit neighborhoods | 0/3 | 0/3 | 994 | 241 |
| First hit neighborhood | 0/3 | 3/3 | 883 | 127 |
| First hit neighborhood, constrained answer | 3/3 | 3/3 | 903 | 127 |

Each retrieval arm made one recovery per seed and no command reruns.
Evidence tokens count the recovered text in isolation and are already
represented in the model input. The free-form first-hit arm omitted the
namespace and wrapped its output in Markdown. The three-neighborhood
arm saw the actual duration and repeatedly chose a neighboring test's
17 ms. With the same prompt instruction and schema, the full-output
control got every duration but assigned each to a different identifier.
The two constrained arms differ in the evidence supplied to the model.
Compared to the free-form arms, the constraint changes both the prompt
instruction and the schema.

With `--multiline --adversarial`, the negated warm-cache decoy ranked
first and the target ranked second on all three seeds. The first-hit
constrained arm retrieved the adjacent target identifier but missed
its timing record and scored 0/3 in 933 model tokens. Three hit
neighborhoods retrieved both records and still scored 0/3 in 1,000
tokens. Neither policy has evidence for default activation.

### Wider neighborhoods under the same answer constraint

The following paired trials use the same model, fixture seeds and answer
schema. The two expansions retrieved the timing record on all six
standard and adversarial trials per arm. Neither expansion produced an
exact answer. The smaller view's three standard passes survived the
rerun with 908 model tokens.

| Constrained neighborhood | Standard passes / tokens | Adversarial passes / tokens | Adversarial timing recall |
| --- | ---: | ---: | ---: |
| First hit, radius 1 | 3/3 / 908 | 0/3 / 930 | 0/3 |
| First hit, radius 2 | 0/3 / 991 | 0/3 / 1,067 | 3/3 |
| Three hits, radius 1 | 0/3 / 1,039 | 0/3 / 1,174 | 3/3 |

Reproduce using `--multiline --arms hypercompact-query-around-structured
hypercompact-query-around-wide-structured hypercompact-query-around-three-structured`
with and without `--adversarial`. Every trial used one recovery and zero
Cargo reruns. The harness supplied the retrieval query. The point is to isolate a
failure after retrieval: the correct records can be present while the
model pairs them incorrectly.

### Ranked search scan cost

Using Go's streaming field iterator removes the allocation of a slice
of words on each scanned line. On an AMD Ryzen 7 5700X, at 10,001 lines
and three returned neighborhoods, medians across five samples went from
2.40 to 1.50 ms, from 1,911,476 to 1,111,137 allocated bytes, and from
10,034 to 32 allocations per search. The Go benchmark reuses a parsed
artifact, checks the top line and measures related search only. It omits
artifact loading and CLI process startup. Reproduce with
`go test ./internal/domain/evidence -run '^$' -bench '^BenchmarkRelatedSearch$'
-benchtime=250ms -count=5`. Compare against the same benchmark with
`strings.FieldsFunc` in the term loop.

The next revision retains scores for only the requested hits. It still
records each matching line's term mask because relevance weights depend
on frequencies across the entire artifact. Original line order breaks
ties, including when several hits tie at the result limit. Against the
streaming iterator with a full stable sort, five new samples of the
same benchmark moved from 1.47 to 1.24 ms median, 1,111,134 to 686,388
allocated bytes and 32 to 30 allocations per search. This measures a
dense 10,001-line artifact with a three-hit limit. It provides no claim
about end-to-end recovery latency or model success.

### Ranked neighborhoods with explicit boundaries

The `hypercompact-query-around-grouped` arm prints each ranked hit with
its original matching line and the returned range. This repeats text
where neighborhoods overlap. Compared to
`hypercompact-query-around-three-structured`, both forms scored 0/3
on the standard fixture and 0/3 with the negated decoy. Grouping increased
total model tokens from 1,045 to 1,507 on the standard fixture and from
1,111 to 1,516 with the decoy. Both arms used three recoveries across
three seeds and zero Cargo reruns. These results do not support adding
rank headers or repeating overlaps in the default evidence view.

### Exact ranges via byte offsets

The index now records line boundaries as byte offsets and slices ranges
directly from the verified original. A benchmark that builds the index
and returns one neighborhood over 10,002 lines measured median time
187.7 → 177.4 µs and allocated bytes 163,936 → 81,968 across five samples.
On an already constructed index, the dense related search measured
1.265 → 1.225 ms and 30 → 27 allocations per query. Run
`go test ./internal/domain/evidence -run '^$'
-bench 'Benchmark(RelatedSearch|LiteralNeighborhood)$' -benchtime=250ms -count=5`.
CRLF, blank lines and a final line with no newline remain byte-exact.
A returned in-process range shares the original's backing storage for
the lifetime of the result. CLI and MCP serialize these ranges per request.

### Opt-in routing with persisted decisions

The filesystem adapter's `ProjectRouted` entry point scores candidates
using a caller-supplied cost function. The literal is always available.
The approved alternatives at this entry point are the versioned Go
stack views. Candidate text must match replay using the final
recovery ID before the store can publish it. Existing size and quota
checks still apply. The same persisted decision is reused if a call is
retried with different cost assumptions.

Run `go test ./internal/adapters/storage/fs -run TestVersionedProjectionReopensAndKeepsOriginal`.
The test uses injected token costs to verify both selection outcomes,
persistence, reopening, exact recovery and replay compatibility with
legacy decisions. It is an integration test of the routing path. The
CLI and relay still use their existing projection entry points.

The local `router_eval.py` benchmark reports `persisted_routing`.
It scores the actual candidate text, including the random reference
generated by the store, with tiktoken 0.12.0 (`o200k_base`). The probe
closes and reopens the session and checks exact recovery of both
stored views. On a synthetic panic of 500 identical frames, the
literal costs 7,509 text tokens.

| Assumed chance of full recovery | Selection | View tokens | Scenario total tokens |
| --- | --- | ---: | ---: |
| 0% | Stack-frame ranges | 62 | 62 |
| 50% | Stack-frame ranges | 65 | 3,830.5 |
| 100% | Literal | 7,509 | 7,509 |

The expected recovery charge includes the command text and full original
under the supplied probability. Random reference IDs vary token counts
slightly between runs. These are scenario costs for artifact text only.
They exclude provider framing, cache usage, retries and model task
success. Reproduce with
`python tests/router_eval.py /tmp/hc-hooks --model gpt-5 --iterations 3`
using a locally built hooks binary.

### Comprehension of long repeated Go stacks

The local model suite's `--stack-only` mode compares literal traces
with the pinned stack-frame representation. Four synthetic cases use
158–165 worker frames. The exact answer checks cover a negated panic
constraint with units, original frame multiplicity, a single changed
hexadecimal offset between identical runs and the final frame's source
path with line number. Each arm receives the same question. Recovery is
available in the representation but this suite measures the first
answer from the supplied evidence.

```sh
OPENBLAS_NUM_THREADS=1 /path/to/local-model/bin/python tests/router_model_eval.py \
  /path/to/qwen2.5-1.5b-instruct-q4_k_m.gguf --stack-only --batch-threads 8
```

| Local model (Q4_K_M) | Literal exact / tokens | Folded exact / tokens |
| --- | ---: | ---: |
| Qwen2.5-0.5B-Instruct | 0/4 / 14,423 | 3/4 / 651 |
| Qwen2.5-1.5B-Instruct | 0/4 / 14,426 | 3/4 / 658 |

The literal bound answers both contained the right constraint with
an extra `panic:` prefix, so they failed the verbatim-format check.
The folded 0.5B answer appended an extra field to the location. The
folded 1.5B answer confused the changed instruction offset with a frame
argument. In these fixtures the view improved exact answers per token,
but the evidence does not establish reliability across models or stack
shapes. Timing is omitted because the experiment only compares model
answers and tokens, and the initial parallel runs were stopped after
oversubscribing the CPU.

### Stack offset annotations and answer shape

The `--stack-annotations` experiment compares the original fold with
two additive views. One labels the source location and instruction
offset of every retained frame. The other labels an offset between
two displayed locations when both neighbors have the same source and
offset and the middle location differs only in offset. The variants
retain all existing text. The annotations do not depend on the
question and run only in the benchmark harness.

| Across both local Qwen models | Free output exact / tokens | Hex-only offset exact / tokens |
| --- | ---: | ---: |
| Pinned fold | 6/8 / 1,309 | 6/8 / 1,299 |
| Label every location | 5/8 / 1,734 | 5/8 / 1,724 |
| Label only the changed offset | 6/8 / 1,344 | 7/8 / 1,332 |

The targeted label led the 1.5B model to mention `0x3f` in a sentence.
Applying the same hexadecimal grammar to all variants on the offset
question made that answer exact. With the grammar, the baseline still
gave the frame argument `0x3` and the dense labels led to `0x17`.
The 0.5B model already answered the offset correctly with the pinned
fold. This single synthetic exception motivates further tests with
held-out offsets and trace shapes. It does not justify changing the
persisted codec or adding headers to all locations.

Run the same model command as above with `--stack-annotations` in
place of `--stack-only`, then rerun with `--constrain-offsets`.

#### Held-out synthetic stack shapes

The `--stack-holdout --constrain-offsets` workload varies arguments,
offsets, paths and run lengths across four new stacks. Two contain
exceptions at multiple locations. A fifth control changes an argument
while keeping the offset unchanged. Both annotation variants were
verified to leave that control's representation byte-identical to the
baseline. Results pool the two Qwen models, each answering five
questions per arm.

| Representation | Exact answers | Model tokens |
| --- | ---: | ---: |
| Pinned fold | 0/10 | 2,539 |
| Changed offset annotation | 6/10 | 2,727 |
| Changed offset annotation with source location | 7/10 | 2,802 |

The source location resolved one additional case where the 1.5B model
had chosen a recurring offset and the prompt named the target path.
That model still missed one of the two multi-exception fixtures.
Both models failed the unchanged-offset control in all arms.
This evidence is limited to generated stacks and an explicit offset
question with hexadecimal-constrained output. The annotation remains
in the evaluation harness.

The candidate generator now implements the source-labeled experiment
as `stack-offset-exceptions`. The Go implementation checks the full
frame records in the original before emission. A singleton must have
identical immediate neighbors, the same frame header and source
location, and a different instruction offset. An intervening
goroutine boundary or a change in the argument or source location
prevents the annotation. Removing the generated annotation yields
the pinned fold byte for byte.

The same held-out benchmark now reads the Go candidate directly in
place of constructing that variant in Python. The four exception
fixtures per model reproduced the earlier results. The no-annotation
control is evaluated using the pinned view for that arm. This keeps
the prior strict totals at 7/10 in 2,802 model tokens.

### Persisting annotated stack views

Opt-in routing can now persist the exact annotated view as
`codec/v1/stack-offset-exceptions`. The integration test reopens a store
containing a legacy fold, a pinned baseline stack, the annotated stack
and a literal decision. It verifies exact recovery and stable replay.
Both stack codecs remain outside the normal hook and relay paths.

The `persisted_offset_routing` benchmark uses a 500-frame panic with
one offset change and tiktoken's `o200k_base` tokenizer. With no recovery
charged to either variant, the router selected the baseline fold at
110 tokens. With full recovery assumed in 10% of baseline-fold uses
and 0% of annotated uses, it selected the annotated view at 126 tokens.
When both were assumed to require full recovery, it kept the 7,509-token
literal. The assumed recovery rates exercise the selector and have no
empirical calibration. Both stored views recovered the original exactly
after reopening. Reproduce with the `router_eval.py` command above.

## Voluntary recovery on stack holdouts

The `--stack-holdout --recover-stack` mode lets the model answer with a
hexadecimal offset or request `RECOVER` once. The harness returns the
exact fixture text and then constrains the final answer to hexadecimal.
The two calls' token counts are summed when recovery occurs. Returned
artifact tokens are counted separately and already contribute to the
second call. This is a local simulation of supplying evidence and
does not exercise the production recovery command.

| Representation across both Qwen models | Exact | Model tokens | Recovery requests |
| --- | ---: | ---: | ---: |
| Pinned fold | 0/10 | 2,698 | 0 |
| Changed offset annotation | 6/10 | 2,887 | 0 |
| Changed offset annotation with source location | 8/10 | 2,961 | 0 |
| Pointer-only control | 0/2 | 2,261 | 1 |

The 0.5B model read part of the reference ID as an offset in the control.
The 1.5B model requested the original, received 1,879 artifact tokens and
still gave an incorrect answer. Both models answered directly on every
folded view, including the wrong answers. The availability of recovery
did not make them reliably seek missing evidence. It also changed the
prompt and grammar, so the extra correct response relative to the earlier
holdout run cannot be attributed to a recovery. These observations do
not justify assuming a lower recovery cost for one codec in production.

```sh
OPENBLAS_NUM_THREADS=1 /path/to/local-model/bin/python tests/router_model_eval.py \
  /path/to/qwen2.5-1.5b-instruct-q4_k_m.gguf --stack-holdout --recover-stack
```

Note: the Qwen2.5-0.5B and Qwen2.5-1.5B runs above are kept as a historical baseline. The local-model evaluations below use Qwen3.5-0.8B and Qwen3.5-2B through `llama-server` with thinking disabled.

---

## Versioned `codec/v1/*` candidates, invariants, and fallback calibration

Measured in `/tmp/hc-router-baseline/final-router-eval.json` (`new_codecs_and_calibration`, `o200k_base`, `tiktoken 0.12.0`) via `tests/routerprobe` (`invariants`, `estimate`, `policy`):

| Fixture | Candidate | Bytes | Exact tokens | Verified | `EstimateTokens` | Est / Exact |
| --- | --- | ---: | ---: | --- | ---: | ---: |
| `table_schema` | `literal` | 748 | 339 | `true` | 300 | 0.885 |
| `mixed_tests` | `literal` | 1,158 | 382 | `true` | 463 | 1.212 |
| `path_prefix` | `literal` | 1,715 | 450 | `true` | 623 | 1.384 |
| `path_prefix` | `existing-fold` | 1,085 | 394 | `false` | 440 | 1.117 |
| `path_prefix` | `codec/v1/search-grouped` | 1,067 | 391 | `true` | 424 | 1.084 |
| `search_grouped` | `literal` | 980 | 240 | `true` | 344 | 1.433 |
| `search_grouped` | `existing-fold` | 448 | 147 | `false` | 169 | 1.150 |
| `search_grouped` | `codec/v1/search-grouped` | 430 | 144 | `true` | 160 | 1.111 |

- Protected invariants (`VerifyProtectedInvariants`): the negative probe (`passed: false`) caught 4 missing protected items across classes: `exit-status` (`exit code 2`), `warnings` (`warning: lease must not exceed 17 ms`), `numbers-units` (`17 ms`), and `negations` (`must not`). the positive probe returned `passed: true`.
- Policy selection (`CostPolicy`): selected `literal` (`verified: true`) on the unverified/insufficient-savings probe and `codec/v1/search-grouped` (`verified: true`) when verified and cost-effective.

---

## Multi-encoding and ES/EN representation comparison

Measured in `final-router-eval.json` (`multi_encoding_es_en`):

| Format / Language | Bytes | `o200k_base` tok (B/tok) | `cl100k_base` tok (B/tok) | `p50k_base` tok (B/tok) |
| --- | ---: | ---: | ---: | ---: |
| `prose_en` | 101 | 25 (4.04) | 25 (4.04) | 22 (4.591) |
| `prose_es` | 123 | 29 (4.241) | 34 (3.618) | 41 (3.000) |
| `table_en` | 111 | 42 (2.643) | 42 (2.643) | 42 (2.643) |
| `table_es` | 115 | 45 (2.556) | 47 (2.447) | 48 (2.396) |
| `json_en` | 60 | 19 (3.158) | 19 (3.158) | 23 (2.609) |
| `json_es` | 66 | 24 (2.75) | 24 (2.75) | 27 (2.444) |
| `compact_notation` | 39 | 14 (2.786) | 14 (2.786) | 16 (2.438) |

Spanish prose costs more tokens on older BPE vocabularies (`p50k_base`: 41 ES vs 22 EN; `o200k_base`: 29 ES vs 25 EN).

---

## Short L0 vs enriched L0 marker break-even curves

Measured in `final-router-eval.json` (`marker_breakeven`):

- Marker sizes: `short_l0` = 30 tokens (91 B); `facts_l0` = 49 tokens (168 B, +19 extra tokens); `hint_l0` = 55 tokens (167 B, +25 extra tokens).
- Break-even recovery probabilities: `break_even_switch_prob_hint = 0.00025`, `break_even_avoid_prob_facts = 0.00019`.

| Recovery probability $p$ | `short_l0` expected tok | `hint_l0` expected tok | `facts_l0` expected tok |
| ---: | ---: | ---: | ---: |
| 0.00 | 30.00 | 55.00 | 49.00 |
| 0.01 | 1,029.81 | 55.34 | 49.17 |
| 0.05 | 5,029.05 | 56.70 | 49.85 |
| 0.10 | 10,028.10 | 58.40 | 50.70 |
| 0.25 | 25,025.25 | 63.50 | 53.25 |
| 0.50 | 50,020.50 | 72.00 | 57.50 |
| 1.00 | 100,011.00 | 89.00 | 66.00 |

---

## Terse across formats & ES/EN, and `micro-v1` amortization

Measured in `final-router-eval.json` (`terse_multiformat_es_en` and `micro_amortization`):

| Case | Literal B | Terse B | Literal tok | Terse tok | Delta tok | Token savings |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `test_summary_en` | 61 | 28 | 14 | 10 | -4 | 28.57% |
| `test_summary_es` | 73 | 26 | 18 | 13 | -5 | 27.78% |
| `diagnostic_en` | 91 | 45 | 26 | 16 | -10 | 38.46% |
| `diagnostic_es` | 105 | 49 | 30 | 16 | -14 | 46.67% |
| `status_prose_en` | 110 | 50 | 29 | 21 | -8 | 27.59% |
| `status_prose_es` | 115 | 54 | 34 | 22 | -12 | 35.29% |

For `micro-v1` multi-turn amortization (`literal` = 14 tok/turn, `terse` = 10 tok/turn, `micro_msg` = 6 tok/turn, `micro_dict` = 27 tok, `terse_with_pointer` = 34 tok/turn, `micro_with_pointer` = 31 tok/turn):

| Horizon (turns) | Literal | Terse | `micro-v1` (cold dict) | `micro-v1` (cached dict) | Terse + ptr | `micro-v1` + ptr | Beats literal / terse (cold) |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 1 | 14 | 10 | 33 | 33 | 34 | 58 | `false` / `false` |
| 5 | 70 | 50 | 57 | 69 | 170 | 182 | `true` / `false` |
| 10 | 140 | 100 | 87 | 114 | 340 | 337 | `true` / `true` |
| 50 | 700 | 500 | 327 | 474 | 1,700 | 1,577 | `true` / `true` |

---

## Capacity pressure, anchored checkpoint, and cache-vs-local separation

Measured in `final-router-eval.json` (`checkpoint_pressure_trials`) via `tests/routerprobe checkpoint`:

| Reserve | Recommended action | `needs_native_compaction` | Unchanged prefix tok | Est. cache write tok | Bust events | Checkpoint non-empty |
| ---: | --- | --- | ---: | ---: | ---: | --- |
| 80 | `native_compact` | `true` | 3,644 | 0 | 0 | `true` |
| 300 | `mask` | `false` | 1,223 | 1,246 | 1 | `true` |
| 3,500 | `native_compact` | `true` | 3,644 | 0 | 0 | `true` |

---

## Full 9-arm matrix evaluation

Measured in `/tmp/hc-router-baseline/final-matrix-eval.json` (`environment: local-fixture-harness`, `model: gpt-5`, `encoding: o200k_base`, `cost_model: gpt-5.4`, `paid_api_calls: false`, 6 scenarios per arm, `bytes_before = 326,145`, `output_tokens = 48`, `reruns = 0`, `retries = 0`):

| Arm | Success | Input tok | Cached tok | Cache write | Bytes after | Est. cost (USD) | p50 / p95 / p99 (ms) | Recov. (tok) | Calls | Fact / Entity / Exact | Cache inv. | Storage (B) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: | ---: | --- | ---: | ---: |
| `native` | 1.0000 | 112,576 | 56,287 | 0 | 326,145 | $0.15551425 | 0.00 / 0.00 / 0.00 | 0 (0) | 6 | 1.0000 / 1.0000 / 0.8333 | 0 | 0 |
| `hc-current` | 0.6667 | 11,120 | 4,445 | 0 | 9,847 | $0.01851875 | 17.19 / 27.25 / 27.55 | 1 (7,509) | 7 | 1.0000 / 0.7500 / 0.8333 | 0 | 350,460 |
| `caveman` | 1.0000 | 112,092 | 44,833 | 0 | 324,340 | $0.18007575 | 0.52 / 14.55 / 18.01 | 0 (0) | 6 | 1.0000 / 1.0000 / 0.8333 | 0 | 0 |
| `index` | 0.6667 | 3,644 | 1,638 | 0 | 9,847 | $0.00614450 | 17.19 / 27.46 / 27.59 | 1 (33) | 7 | 1.0000 / 0.7500 / 0.8333 | 0 | 350,460 |
| `progressive` | 0.6667 | 3,678 | 1,838 | 0 | 9,847 | $0.00577950 | 17.19 / 33.74 / 35.37 | 2 (67) | 8 | 1.0000 / 0.7500 / 0.8333 | 0 | 350,460 |
| `terse` | 0.5000 | 3,619 | 1,625 | 0 | 9,872 | $0.00611125 | 17.19 / 25.32 / 27.16 | 0 (0) | 6 | 0.9167 / 0.7500 / 0.6667 | 0 | 350,359 |
| `micro-v1` | 1.0000 | 112,620 | 39,415 | 27 | 326,151 | $0.19358625 | 17.19 / 25.32 / 27.16 | 0 (0) | 6 | 1.0000 / 1.0000 / 0.8333 | 1 | 102 |
| `token-router` | 0.8333 | 2,988 | 1,343 | 0 | 8,072 | $0.00516825 | 17.19 / 35.96 / 40.64 | 1 (34) | 7 | 1.0000 / 0.8333 / 0.8333 | 0 | 350,257 |
| `full-router` | 0.8333 | 3,833 | 1,915 | 0 | 12,354 | $0.00599375 | 17.19 / 36.78 / 41.67 | 1 (56) | 7 | 1.0000 / 0.8333 / 0.8333 | 0 | 336,297 |

---

## Local Qwen3.5-0.8B and Qwen3.5-2B runs (`llama-server`, thinking disabled)

Executed with `llama.cpp` (`llama-server`, build `b12952` `1.1.0-dev` CUDA 12.8, `thinking_disabled: true`, `temperature: 0`, `seed: 42`):

- Qwen3.5-0.8B-Q4_K_M: [`unsloth/Qwen3.5-0.8B-GGUF`](https://huggingface.co/unsloth/Qwen3.5-0.8B-GGUF/resolve/main/Qwen3.5-0.8B-Q4_K_M.gguf) (`sha256: bd258782e35f7f458f8aced1adc053e6e92e89bc735ba3be89d38a06121dc517`)
- Qwen3.5-2B-Q4_K_M: [`unsloth/Qwen3.5-2B-GGUF`](https://huggingface.co/unsloth/Qwen3.5-2B-GGUF/resolve/main/Qwen3.5-2B-Q4_K_M.gguf) (`sha256: aaf42c8b7c3cab2bf3d69c355048d4a0ee9973d48f16c731c0520ee914699223`)

### Multiformat ES/EN (`final-model-qwen35-*-multiformat.json`)

Both `Qwen3.5-0.8B` and `Qwen3.5-2B` passed 8/8 (`table-es`: 94 tok, `json-en`: 61 tok, `terse-en`: 46 tok, `terse-es`: 54 tok, `table-en`: 86 tok, `compact-notation`: 53 tok, `prose-en`: 69 tok, `prose-es`: 80 tok).

### Fixtures (`final-model-qwen35-*-fixtures.json`)

| Kind | Qwen3.5-0.8B passes (tok) | Qwen3.5-2B passes (tok) |
| --- | ---: | ---: |
| `terse` | 2/2 (163) | 2/2 (163) |
| `micro-v1` | 2/2 (211) | 2/2 (211) |
| `dependency-version-runs` | 1/1 (139) | 1/1 (139) |
| `literal` | 3/5 (1,156) | 5/5 (1,156) |
| `compiler-columnar` | 0/1 (289) | 1/1 (289) |
| `compiler-delta` | 0/1 (280) | 0/1 (280) |
| `stack-frame-ranges` | 0/1 (149) | 1/1 (151) |

### Stack holdouts (`final-model-qwen35-*-holdout.json`, `recover_stack: true`)

| Kind | Qwen3.5-0.8B passes (tok) | Qwen3.5-2B passes (tok) |
| --- | ---: | ---: |
| `stack-frame-ranges` | 1/5 (1,397) | 1/5 (1,397) |
| `stack-labeled-exception` | 2/5 (1,497) | 4/5 (1,496) |
| `stack-offset-exceptions` | 3/5 (1,532) | 4/5 (1,534) |
| `stack-recovery-control` | 0/1 (112) | 0/1 (111) |

*(Recovery calls triggered: 0 across all holdout rows on both sizes.)*

### Recovery (`final-model-qwen35-*-recovery.json`, 2 trials per arm)

| Arm | Qwen3.5-0.8B successes (tok) | Qwen3.5-2B successes (tok) |
| --- | ---: | ---: |
| `native` | 0/2 (14,701) | 0/2 (14,716) |
| `hypercompact-search` | 0/2 (550) | 0/2 (549) |
| `hypercompact-guided-search` | 0/2 (588) | 0/2 (615) |
| `hypercompact-query-view` | 0/2 (734) | 0/2 (731) |
| `hypercompact-query-lines` | 0/2 (612) | 0/2 (595) |
| `hypercompact-query-structured` | 0/2 (636) | 0/2 (629) |
| `hypercompact-query-choice` | 0/2 (439) | 2/2 (432) |
| `hypercompact-query-pairwise` | 0/2 (783) | 2/2 (792) |
| `hypercompact-query-top1` | 2/2 (0 model tok) | 2/2 (0 model tok) |
