# /// script
# requires-python = ">=3.12"
# dependencies = ["numpy==2.5.5", "matplotlib==3.11.2"]
# ///
"""Chart ledger. Horizontal bars start at zero and encode the sum of nine
received message sizes in decimal MB. Each row is a transport and each hue
a treatment. Timing dots show the 30 paired observations in order; horizontal
rules locate within-series medians in ms. Labels are computed from raw JSON.
"""

import argparse
import json
from pathlib import Path

import matplotlib as mpl

mpl.use("Agg")
import matplotlib.pyplot as plt
import numpy as np

try:
    import fvstyle as fv
except ImportError:
    fv = None

# Keep the rendering portable without requiring a private plotting environment.
colors = fv.HUES if fv else {"vteal": "#4F8FA5", "vgray": "#85898F"}
neutral = fv.NEUTRALS if fv else {"vink": "#3A3F45", "vmist": "#D8DBDE"}
ink, mist, grey = neutral["vink"], neutral["vmist"], colors["vgray"]
teal = fv.EDGE["vteal_edge"] if fv else "#3A6E80"
mpl.rcParams.update(
    {
        "font.family": "DejaVu Sans",
        "font.size": 11,
        "text.color": ink,
        "xtick.color": ink,
        "ytick.color": ink,
        "axes.spines.top": False,
        "axes.spines.right": False,
        "axes.spines.left": False,
        "axes.spines.bottom": False,
        "svg.hashsalt": "imagebudget",
        "svg.fonttype": "path",
        "axes.axisbelow": True,
        "figure.facecolor": "white",
    }
)


def save(fig, folder, name):
    fig.canvas.draw()
    if fv:
        # Bars are directly labeled in MB and grouped by transport. The
        # scatter title and caption supply units and the x index.
        problems = fv.audit(fig, ignore=["missing-axis-label"])
        if problems:
            raise ValueError(problems)
    artists = [
        t for t in fig.findobj(mpl.text.Text) if t.get_visible() and t.get_text()
    ]
    boxes = [t.get_window_extent() for t in artists]
    for i, box in enumerate(boxes):
        assert fig.bbox.contains(*box.min) and fig.bbox.contains(*box.max), artists[
            i
        ].get_text()
        for j, other in enumerate(boxes[:i]):
            assert not box.overlaps(other), (
                artists[i].get_text(),
                artists[j].get_text(),
            )
    fig.savefig(
        folder / (name + ".svg"), metadata={"Date": None, "Creator": "ImageBudget"}
    )
    # Matplotlib leaves trailing blanks in multiline SVG paths.
    svg = folder / (name + ".svg")
    svg.write_text(
        "".join(line.rstrip() + "\n" for line in svg.read_text().splitlines())
    )
    fig.savefig(folder / (name + ".png"), dpi=180)
    plt.close(fig)


def payload(data, folder):
    fig = plt.figure(figsize=(10.2, 4.05))
    ax = fig.add_axes([0.233, 0.235, 0.722, 0.58])
    ax.set(xlim=(0, 71), ylim=(-0.62, 3.62), xticks=range(0, 61, 10), yticks=[])
    ax.grid(axis="x", color=mist, linewidth=0.65)
    ax.tick_params(axis="x", length=0, pad=7, labelsize=10)
    fig.text(
        0.035,
        0.907,
        "Total across nine requests",
        weight="bold",
        fontsize=16,
        va="center",
    )
    for x, label, c in [(0.645, "Direct", grey), (0.787, "ImageBudget", teal)]:
        fig.text(x, 0.907, "■", color=c, va="center", fontsize=13)
        fig.text(x + 0.025, 0.907, label, va="center", fontsize=11)
    for y, key, label, detail in [
        (2.62, "http", "HTTP", "Full history"),
        (0.38, "ws", "WebSocket", "Incremental input"),
    ]:
        ax.text(
            -2, y + 0.17, label, ha="right", va="center", weight="bold", fontsize=12
        )
        ax.text(-2, y - 0.23, detail, ha="right", va="center", fontsize=9.5)
        for pos, mode, c in [(y + 0.33, "direct", grey), (y - 0.33, "optimized", teal)]:
            vals = data[key][mode]
            assert len(vals) == 9
            mb = sum(vals) / 1e6
            bar = ax.barh(pos, mb, height=0.5, color=c)[0]
            assert bar.get_x() == 0 and abs(bar.get_width() * 1e6 - sum(vals)) < 1e-5
            ax.text(
                mb + 1,
                pos,
                f"{mb:.2f} MB",
                ha="left",
                va="center",
                weight="bold",
                fontsize=11,
            )
    fig.text(
        0.5,
        0.055,
        "8 synthetic 1280 × 720 tool images and 1 text follow-up  ·  Received by a local test server",
        color=ink,
        fontsize=10,
        ha="center",
    )
    save(fig, folder, "payload")


def timing(data, folder):
    fig = plt.figure(figsize=(10.2, 3.65))
    ax = fig.add_axes([0.075, 0.25, 0.66, 0.53])
    fig.text(0.035, 0.89, "Time per image request (ms)", fontsize=16, weight="bold")
    samples = data["ms"]
    count = len(samples["image_cold"])
    limit = max(samples["image_cold"]) * 1.12
    assert count == len(samples["image_warm"]) == 30
    ax.set(xlim=(0.5, count + 0.5), ylim=(0, limit), xticks=[1, 5, 10, 15, 20, 25, 30])
    ax.set_yticks([y for y in ax.get_yticks() if 0 <= y <= limit])
    ax.tick_params(length=0, pad=8, labelsize=10)
    ax.grid(axis="y", color=mist, linewidth=0.65)
    for key, c, label in [
        ("image_cold", grey, "First view"),
        ("image_warm", teal, "Cached replay"),
    ]:
        series = samples[key]
        p50 = np.median(series)
        ax.plot(range(1, count + 1), series, "o", color=c, markersize=4.5)
        ax.axhline(p50, linewidth=1.3, color=c)
        ax.text(
            count + 1.4,
            p50,
            label + "\n" + f"{p50:.2f} ms median",
            va="center",
            weight="bold",
            color=ink,
            linespacing=1.5,
        )
    fig.text(
        0.5,
        0.05,
        "30 synthetic images in test order  ·  Local HTTP round trip  ·  No model inference",
        fontsize=10,
        ha="center",
    )
    save(fig, folder, "replay")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("results", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    args.destination.mkdir(exist_ok=True, parents=True)
    results = json.loads(args.results.read_text())
    if "ws" in results:
        payload(results, args.destination)
    timing(results, args.destination)
