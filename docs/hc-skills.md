# hc-skills design

The proposed local CLI indexes installed skills in place. Each skill retains its instructions, scripts and resources in its original folder. An optional coordinator teaches agents to call the CLI. Any client that can consume text can use a result as a reference.

| Proposed command | Behavior |
| --- | --- |
| `hc-skills index` | Read `SKILL.md` frontmatter from configured roots. Use root and relative path as a stable identity. Distinguish aliases to one directory from different versions with the same name. Report invalid files and conflicts. |
| `hc-skills search "<task>" --project <path>` | Search relevant groups by name and description. Return a bounded list with source, path and selection reason. Fall back to the local catalog if there is no project profile. |
| `hc-skills resolve <id>...` | Topologically order selected skills and their explicit requirements. Deduplicate dependencies and report missing references or a budget overrun. |

The index reads skill files as data. The user chooses roots. Project profiles can match root paths or manifest dependencies. Store `requires` relationships outside authors’ files. Weak or conflicting matches should return explained candidates. A glTF task can select `threejs-loaders` and then resolve its declared `threejs-fundamentals` dependency. Multiple groups can serve one task. Detect cycles before returning a complete selection.

Start with lexical retrieval such as BM25, with and without explicit graph expansion. Evaluate embeddings or model-assisted selection if failures demonstrate a need. Move specialized skills outside auto-discovery roots for the isolated pilot. Test native activation when frontmatter, slash commands, plugins, hooks or permissions matter.

For Codex and Claude Code, compare a native coordinator with text retrieval. Verify effective advertised catalogs and permissions. Antigravity work requires a separate session launched directly by the user in its official client. [Codex skills](https://learn.chatgpt.com/docs/build-skills) · [Claude Code skills](https://code.claude.com/docs/en/skills) · [Antigravity skills](https://antigravity.google/docs/skills) · [Repository rule](../AGENTS.md)

The pilot should test WSL and Windows roots, repeatable indexing, symlinks, duplicate names, invalid YAML, cycles, quoted paths and relative resources. Include routine tasks, multi-skill tasks and controls with no relevant skills. Advance when the selector reduces observed input and preserves critical results. [Research and pilot method](research.md)
