#!/usr/bin/env python3
"""Draw matched benchmark comparisons from saved attempts."""
import matplotlib as mpl

mpl.use("Agg")
import matplotlib.pyplot as plt

from benchmark_costs import ARCHIVE, load_rows, price_group

MODELS = (("opus", "Claude Opus 5.5"), ("sonnet", "Claude Sonnet 5.5"))
LABELS = {
    "native": "Native",
    "hypercompact": "Hypercompact hooks",
    "caveman-hooks": "Caveman shrink hook",
    "hooks-and-skill": "Hypercompact hooks + skill",
    "hypercompact-skill": "Hypercompact skill",
    "caveman-skill": "Caveman skill",
    "hypercompact-hooks": "Hypercompact hooks",
    "hypercompact-full": "Hypercompact hooks + skill",
    "caveman-full": "Caveman hooks + skill",
}
COLORS = {
    "native": "#a8bbc6",
    "hypercompact": "#55d8bc",
    "caveman-hooks": "#ffc48c",
    "hooks-and-skill": "#91e6d3",
    "hypercompact-skill": "#55d8bc",
    "caveman-skill": "#ffc48c",
    "hypercompact-hooks": "#55d8bc",
    "hypercompact-full": "#91e6d3",
    "caveman-full": "#ffd9b3",
}
BG = "#0e181b"
INK = "#f2f1f6"


def _style_pair(tokens_ax, cost_ax, y_labels, title_left, title_right):
    for ax in (tokens_ax, cost_ax):
        ax.set_facecolor(BG)
        ax.tick_params(colors=INK, length=0, labelsize=9)
        ax.set_axisbelow(True)
        ax.xaxis.grid(True, color="#34494b")
        for spine in ax.spines.values():
            spine.set_visible(False)
        ax.set(yticks=range(len(y_labels)), ylim=(len(y_labels) - .5, -.5))
    tokens_ax.set_yticklabels(y_labels)
    cost_ax.set_yticklabels([])
    tokens_ax.set_title(title_left, loc="left", color=INK, weight="bold")
    cost_ax.set_title(title_right, loc="left", color=INK)


def render(suite, title):
    fig, axes = plt.subplots(len(MODELS), 2, figsize=(12, 6.0))
    fig.patch.set_facecolor(BG)
    fig.subplots_adjust(left=.26, right=.96, top=.82, bottom=.12, wspace=.35, hspace=.68)
    fig.text(.055, .93, title, color=INK, fontsize=24, weight="bold")
    token_title = "Output tokens" if suite == "skills" else "Input tokens"
    fig.text(.055, .875, f"{token_title} and estimated API cost across all attempts",
             color="#b2c5c7", fontsize=12)
    for (model, label), (tokens_ax, cost_ax) in zip(MODELS, axes):
        rows = load_rows(ARCHIVE / f"{suite}-{model}.jsonl")
        arms = [arm for arm in LABELS if any(row["arm"] == arm for row in rows)]
        groups = [[row for row in rows if row["arm"] == arm] for arm in arms]
        tokens = [[row.get("output_tokens") if suite == "skills" else
                   row.get("total_input", row.get("input_tokens")) for row in group] for group in groups]
        costs = [price_group(group) for group in groups]
        y_labels = [
            f"{LABELS[arm]}  {sum(bool(row.get('passed', row.get('correct'))) for row in group)}/{len(group)}"
            for arm, group in zip(arms, groups)
        ]
        _style_pair(tokens_ax, cost_ax, y_labels, label, "Estimated API cost")
        totals = [sum(vals) if all(v is not None for v in vals) else None for vals in tokens]
        tokens_ax.set_xlim(0, max((x for x in totals if x is not None), default=1) * 1.3)
        cost_ax.set_xlim(0, max((c["max_usd"] or 0 for c in costs), default=1) * 1.45 or 1)
        for y, (arm, total, cost) in enumerate(zip(arms, totals, costs)):
            color = COLORS[arm]
            if total is not None:
                tokens_ax.barh(y, total, height=.56, color=color)
            tokens_ax.text(total or 0, y, f"  {total:,}" if total is not None else "Unavailable", va="center", color=INK, fontsize=9)
            lo, hi = cost["min_usd"], cost["max_usd"]
            if cost["priced_attempts"] == cost["attempts"] and hi is not None:
                cost_ax.plot([lo, hi], [y, y], color=color, linewidth=3, marker="o")
                amount = f"${lo:.3f}" if lo == hi else f"${lo:.3f}–${hi:.3f}"
            else:
                hi, amount = 0, "Incomplete usage"
            cost_ax.text(hi, y, "  " + amount, va="center", color=INK, fontsize=9)
    fig.text(.055, .04, "Labels show passes / attempts. Cache conditions varied.",
             color="#b2c5c7", fontsize=10)
    fig.savefig(ARCHIVE.parent / "assets" / f"benchmark-{suite}.png", dpi=160)
    plt.close(fig)


def render_long():
    rows = load_rows(ARCHIVE / "long-sonnet.jsonl")
    order = ("native", "hypercompact-hooks", "caveman-hooks", "hypercompact-full", "caveman-full")
    arms = [arm for arm in order if any(r["arm"] == arm for r in rows)]
    groups = [[r for r in rows if r["arm"] == arm] for arm in arms]
    totals = [sum(r.get("total_input") or 0 for r in g) for g in groups]
    costs = [sum((r.get("token_cost") or {}).get("min_usd") or 0 for r in g) for g in groups]
    y_labels = [
        f"{LABELS.get(arm, arm)}  {sum(bool(r.get('passed')) for r in g)}/{len(g)}"
        for arm, g in zip(arms, groups)
    ]

    fig, (tokens_ax, cost_ax) = plt.subplots(1, 2, figsize=(12, 4.4))
    fig.patch.set_facecolor(BG)
    fig.subplots_adjust(left=.26, right=.96, top=.73, bottom=.17, wspace=.35)
    fig.text(.055, .90, "Long multi-turn sessions", color=INK, fontsize=24, weight="bold")
    fig.text(.055, .82, "Claude Sonnet 5.5 total input tokens and estimated API cost (4 scenarios, 4–6 turns each)",
             color="#b2c5c7", fontsize=11)
    _style_pair(tokens_ax, cost_ax, y_labels, "Input tokens", "Estimated API cost")
    tokens_ax.xaxis.set_major_formatter(mpl.ticker.FuncFormatter(lambda x, _: f"{int(x/1000)}k" if x else "0"))
    tokens_ax.set_xlim(0, max(totals, default=1) * 1.28)
    cost_ax.set_xlim(0, max(costs, default=1) * 1.32)
    for y, (arm, total, cost) in enumerate(zip(arms, totals, costs)):
        color = COLORS[arm]
        tokens_ax.barh(y, total, height=.56, color=color)
        tokens_ax.text(total, y, f"  {total:,}", va="center", color=INK, fontsize=9)
        cost_ax.plot([cost, cost], [y, y], color=color, linewidth=3, marker="o")
        cost_ax.text(cost, y, f"  ${cost:.3f}", va="center", color=INK, fontsize=9)
    fig.text(.055, .05, "Labels show passed scenarios / total. Same model, effort, and seeded order.",
             color="#b2c5c7", fontsize=10)
    fig.savefig(ARCHIVE.parent / "assets" / "benchmark-long.png", dpi=160)
    plt.close(fig)


if __name__ == "__main__":
    render("tools", "Tool-output compaction")
    render("skills", "Response skills")
    render_long()
