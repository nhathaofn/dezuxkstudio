"""Repeatable Windows performance suite. Uses only the Python standard library."""
import argparse
import json
import os
import platform
import re
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
parser = argparse.ArgumentParser()
parser.add_argument("mode", choices=["quick", "full", "soak"])
parser.add_argument("--seconds", type=int)
parser.add_argument("--baseline", type=Path)
args = parser.parse_args()
if args.baseline and not args.baseline.is_file():
    parser.error("baseline file not found")
seconds = args.seconds if args.seconds is not None else (14400 if args.mode == "soak" else 15)
if not 10 <= seconds <= 28800:
    parser.error("duration must be 10..28800 seconds")
base = Path(os.environ["LOCALAPPDATA"]) / "DezuxkStudio" / "performance"
base.mkdir(parents=True, exist_ok=True)
out = Path(tempfile.mkdtemp(prefix=time.strftime("%Y%m%d-%H%M%S-"), dir=base))
print(out, flush=True)
metrics = {}
report = dict(version=2, mode=args.mode, seconds=seconds, host=platform.node(), metrics=metrics,
              commit=subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
              dirty=bool(subprocess.check_output(["git", "status", "--porcelain"])))
log = out / "run.log"


def run(*cmd, timeout=300, **env):
    with log.open("a", encoding="utf8") as f:
        print(*cmd, file=f, flush=True)
        p = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                           env={**os.environ, "DZX_TEST_RECOVERY_DIR": "", **env}, timeout=timeout)
        text = p.stdout.decode("utf8", "replace")
        print(text, file=f)
        if p.returncode:
            raise RuntimeError(text[-1500:])
        return text


def test(pkg, name, prefix, **env):
    print(name, prefix, flush=True)
    text = run("go", "test", "-count=1", "-v", "-run", "^"+name+"$", pkg, **env)
    match = re.search(r"--- PASS: "+name+r" \(([\d.]+)s\)", text)
    if not match or "--- SKIP:" in text:
        raise RuntimeError("missing or skipped test: "+name)
    metrics[prefix+".test_s"] = float(match[1])
    pairs = re.findall(r"METRIC (\w+) ([\d.]+)", text)
    for key in set(k for k, _ in pairs):
        metrics[prefix+"."+key] = statistics.median(float(v) for k, v in pairs if k == key)


def ff(*args):
    run("ffmpeg", "-nostdin", "-v", "error", *args)


def suite(tmp):
    full = args.mode != "quick"
    video = tmp / "source.mp4"
    for codec, size in ([("libx265", "3840x2160")] if full else []) + [("libx264", "1920x1080")]:
        target = video if codec == "libx264" else tmp / "4k.mp4"
        start = time.perf_counter()
        ff("-f", "lavfi", "-i", "testsrc2=size="+size+":rate=30", "-t", "2",
           "-c:v", codec, "-preset", "ultrafast", target)
        ff("-xerror", "-i", target, "-f", "null", "-")
        metrics[codec+".roundtrip_s"] = time.perf_counter()-start
    image = tmp / "frame.png"
    ff("-i", video, "-frames:v", "1", image)
    pkg = "./internal/service/editor"
    for n in ([1000, 5000, 10000, 50000] if full else [1000]):
        test(pkg, "TestPerformanceProject", str(n), DZX_PERF_N=str(n))
    test(pkg, "TestPerformanceWatermark", "watermark", DZX_PERF_IMAGE=str(image))
    test(pkg, "TestKilledWriterRecovery", "recovery")
    test(pkg, "TestCrossTrackDelta", "delta")
    test("./internal/realtime", "TestMultiTrackNegotiation", "negotiation")
    test("./test", "TestEditorWebSocketRoundTrip", "websocket")
    test("./internal/tools/editor", "TestExportNode_LiveFFmpegIfAvailable", "export")
    if full:
        test("./internal/tools/editor", "TestExportNode_LiveFFmpeg_Phase23Matrix", "effects")
    for line in run("node", "frontend/scripts/benchmark-timeline.mjs").splitlines():
        if line.startswith("{"):
            row = json.loads(line)
            metrics[str(row["clips"])+".timeline500_ms"] = float(row["indexedMs"])
    print("WebView2", flush=True)
    path = out / "preview.json"
    run("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File",
        "scripts/benchmark-webview2.ps1", "-Report", path, "-Fixture", video, "-WorkRoot", tmp, "-Seconds", str(seconds),
        *([] if args.mode == "full" else ["-Widths", "1920"]),
        *(["-InputVideo", video] if full else []), timeout=seconds*3+300)
    rows = json.loads(path.read_text("utf-8-sig"))
    for row in rows if isinstance(rows, list) else [rows]:
        report["gpu"] = row["gpu"]
        prefix = str(row["width"])+"."
        for key in ["fps", "p95ms", "PeakDedicatedMiB"]:
            metrics[prefix+key] = row[key]
        if row["droppedVideoFrames"] / row["videoFrames"] > 0.01:
            report.setdefault("warnings", []).append(prefix+"video drops >1%")
        metrics[prefix+"dropPercent"] = 100 * row["droppedVideoFrames"] / row["videoFrames"]
        samples = row["usage"]
        if len(samples) < 2:
            raise RuntimeError("insufficient process samples")
        for key in ["cpu", "ram", "gpu", "privateMiB"]:
            metrics[prefix+key+"Peak"] = max(s[key] for s in samples)
        if len(samples) >= 12:
            k = len(samples)//4
            def memory(group):
                return statistics.median(s["privateMiB"] for s in group)
            growth = memory(samples[-k:])-memory(samples[k:k*2])
            metrics[prefix+"growthMiB"] = growth
            if growth > 128:
                report.setdefault("warnings", []).append(prefix+"memory growth >128 MiB")


with tempfile.TemporaryDirectory(prefix="dzx-fixture-", ignore_cleanup_errors=True) as folder:
    suite(Path(folder))
baseline = args.baseline or base / ("v2-"+args.mode+"-"+str(seconds)+".json")
report["baseline"] = str(baseline)
report["first_run"] = not baseline.exists()
if baseline.exists():
    old = json.loads(baseline.read_text(encoding="utf8"))
    if any(old[k] != report[k] for k in ("version", "host", "mode", "gpu", "seconds")):
        raise RuntimeError("baseline workload or hardware mismatch")
    report["changes_percent"] = {
        key: round(100*(value/old["metrics"][key]-1), 2)
        for key, value in metrics.items() if old["metrics"].get(key)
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
result = json.dumps(report, indent=2)
(out / "report.json").write_text(result, encoding="utf8")
if not baseline.exists():
    with baseline.open("x", encoding="utf8") as f:
        f.write(result)
print(result)
