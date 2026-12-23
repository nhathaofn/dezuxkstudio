"""Compare performance reports without interpreting signed memory deltas as ratios."""


def compare(report, old):
    for key in ("version", "host", "mode", "gpu", "seconds"):
        if key not in report or old.get(key) != report[key]:
            raise RuntimeError(f"baseline workload or hardware mismatch: {key}")
    metrics = report["metrics"]
    previous = old["metrics"]
    report["missing_current"] = sorted(previous.keys() - metrics.keys())
    report["missing_baseline"] = sorted(metrics.keys() - previous.keys())
    report["changes_mib"] = {
        key: round(value - previous[key], 2)
        for key, value in metrics.items()
        if key.endswith("growthMiB") and previous.get(key) is not None
    }
    report["changes_percent"] = {
        key: round(100 * (value / previous[key] - 1), 2)
        for key, value in metrics.items()
        if not key.endswith("growthMiB") and previous.get(key)
    }
    for key, value in metrics.items():
        before = old["metrics"].get(key)
        if key.endswith("dropPercent"):
            if before is not None and value > before + 1:
                report.setdefault("warnings", []).append(f"{key}: +{value-before:.2f} pp")
            continue
        if not before or key.endswith(("Peak", "growthMiB")) or (key.endswith("test_s") and before < 0.1):
            continue
        delta = value / before - 1
        if (key.endswith("fps") and delta < -0.2) or (not key.endswith("fps") and delta > 0.2):
            report.setdefault("warnings", []).append(f"{key}: {delta:+.1%}")
