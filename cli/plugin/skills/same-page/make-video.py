# /// script
# requires-python = ">=3.10,<3.13"
# dependencies = ["kokoro-onnx==0.6.1", "soundfile==0.14.0"]
# ///
"""Make the same-page video from a beat file. See video.md for the beat file.

Usage: uv run --script make-video.py <folder>/beats.json [--voice af_heart]

Writes into the beat file's folder: same-page.mp4, narration.md (each spoken line
with its time), stills/ (one frame at the end of each scene), and the parts it
built them from. A rerun voices only the lines that changed.
"""
import argparse, hashlib, html, json, os, pathlib, shutil, subprocess, sys, time, urllib.request

HYPERFRAMES = "hyperframes@0.10.15"
BEAT_GAP, HOLD, TAIL = 0.35, 2.0, 0.5
MODEL_FILES = {
    "kokoro-v1.0.onnx": (325_532_387, "7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5"),
    "voices-v1.0.bin": (28_214_398, "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d"),
}
MODEL_URL = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/"
SHOW_KINDS = {"h1": str, "h2": str, "term": list, "flow": list, "card": list, "decision": list,
              "because": list, "step": str, "out": str, "question": list, "code": list}
e = html.escape


def fail(msg):
    sys.exit(f"make-video: {msg}")


def load_beats(path):
    try:
        doc = json.loads(path.read_text())
    except (OSError, ValueError) as err:
        fail(f"cannot read {path}: {err}")
    if not isinstance(doc.get("title"), str) or not doc.get("scenes"):
        fail("the beat file needs a title and at least one scene")
    decisions = set()
    for si, sc in enumerate(doc["scenes"], 1):
        if not isinstance(sc.get("kicker"), str) or not sc.get("beats"):
            fail(f"scene {si} needs a kicker and at least one beat")
        for bi, b in enumerate(sc["beats"], 1):
            where = f"scene {si} beat {bi}"
            show = b.get("show")
            if not isinstance(b.get("say"), str) or not b["say"].strip():
                fail(f"{where}: 'say' must be text")
            if not isinstance(show, dict) or len(show) != 1:
                fail(f"{where}: 'show' must have exactly one of {', '.join(SHOW_KINDS)}")
            (kind, value), = show.items()
            if kind not in SHOW_KINDS or not isinstance(value, SHOW_KINDS[kind]):
                fail(f"{where}: unknown kind or wrong value for '{kind}'")
            if kind in ("term", "card", "decision", "because", "question") and len(value) != 2:
                fail(f"{where}: '{kind}' takes two items")
            if kind == "decision":
                decisions.add((si, value[0]))
            if kind == "because" and (si, value[0]) not in decisions:
                fail(f"{where}: 'because' {value[0]} comes before its decision in this scene")
    return doc


def model_file(name):
    size, sha = MODEL_FILES[name]
    home = pathlib.Path.home()
    for found in (home / ".cache/same-page/kokoro" / name, home / ".cache/hyperframes/tts/models" / name,
                  home / ".cache/hyperframes/tts/voices" / name):
        if found.is_file() and found.stat().st_size == size:
            return found
    dest = home / ".cache/same-page/kokoro" / name
    dest.parent.mkdir(parents=True, exist_ok=True)
    print(f"downloading {name} ({size // 1_000_000} MB), once")
    part = dest.with_suffix(".part")
    digest = hashlib.sha256()
    with urllib.request.urlopen(MODEL_URL + name) as resp, part.open("wb") as out:
        while chunk := resp.read(1 << 20):
            digest.update(chunk)
            out.write(chunk)
    if digest.hexdigest() != sha:
        part.unlink()
        fail(f"{name}: the download does not match its sha256")
    part.rename(dest)
    return dest


def voice_lines(doc, work, voice):
    import soundfile as sf
    cache = work / "voice"
    cache.mkdir(exist_ok=True)
    kokoro, made, lines = None, 0, []
    for sc in doc["scenes"]:
        for b in sc["beats"]:
            wav = cache / (hashlib.sha1(f"{voice}|{b['say']}".encode()).hexdigest()[:16] + ".wav")
            if not wav.exists():
                if kokoro is None:
                    from kokoro_onnx import Kokoro
                    kokoro = Kokoro(str(model_file("kokoro-v1.0.onnx")), str(model_file("voices-v1.0.bin")))
                samples, rate = kokoro.create(b["say"], voice=voice, speed=1.0, lang="en-us")
                sf.write(wav, samples, rate)
                made += 1
            lines.append((wav, sf.info(wav).duration))
    print(f"voice: {made} new lines, {len(lines) - made} unchanged")
    return lines


def timeline(doc, lines):
    at, scenes, it = 0.0, [], iter(lines)
    for sc in doc["scenes"]:
        s0, beats = at, []
        for b in sc["beats"]:
            wav, secs = next(it)
            beats.append({"at": at, "secs": secs, "wav": wav, **b})
            at += secs + BEAT_GAP
        at += HOLD - BEAT_GAP
        scenes.append({"start": s0, "end": at, "kicker": sc["kicker"], "beats": beats})
    scenes[-1]["end"] += TAIL
    return scenes


def mix_voice(scenes, out):
    parts = [b for sc in scenes for b in sc["beats"]]
    inputs, chains = [], []
    for i, b in enumerate(parts):
        inputs += ["-i", str(b["wav"])]
        chains.append(f"[{i}]adelay={int(b['at'] * 1000)}:all=1[a{i}]")
    joined = "".join(f"[a{i}]" for i in range(len(parts)))
    graph = ";".join(chains) + f";{joined}amix=inputs={len(parts)}:normalize=0,apad=whole_dur={scenes[-1]['end']:.3f}[out]"
    subprocess.run(["ffmpeg", "-v", "error", "-y", *inputs, "-filter_complex", graph, "-map", "[out]",
                    "-ar", "24000", "-ac", "1", str(out)], check=True)


def item(eid, kind, v):
    if kind == "h1": return f'<h1 id="{eid}">{e(v)}</h1>'
    if kind == "h2": return f'<h2 id="{eid}">{e(v)}</h2>'
    if kind == "term": return f'<div class="term hl" id="{eid}"><b>{e(v[0])}</b> {e(v[1])}</div>'
    if kind == "flow": return f'<div class="flow hl" id="{eid}">' + '<span class="arrow">→</span>'.join(f'<span class="node">{e(x)}</span>' for x in v) + "</div>"
    if kind == "card": return f'<div class="card hl" id="{eid}"><div class="label">{e(v[0])}</div><div class="text">{e(v[1])}</div></div>'
    if kind == "question": return f'<div class="q hl" id="{eid}"><div class="ask">{e(v[0])}</div><div class="g">{e(v[1])}</div></div>'
    if kind == "code": return f'<pre class="code hl" id="{eid}">' + "\n".join(f'<span class="cmd">{e(x)}</span>' if x.startswith("$ ") else e(x) for x in v) + "</pre>"
    raise AssertionError(kind)


def page(doc, scenes):
    body, anim = [], []
    chapters = "".join(f'<span id="ch{i}" data-on="{int(i == 0)}">{e(sc["kicker"])}</span>' for i, sc in enumerate(scenes))
    for si, sc in enumerate(scenes):
        parts, rows, steps, outs = [f'<div class="kicker">{e(sc["kicker"])}</div>'], {}, [], []
        for bi, b in enumerate(sc["beats"]):
            eid = f"s{si}b{bi}"
            (kind, v), = b["show"].items()
            if kind == "decision": rows[v[0]] = [f'<div class="row hl" id="{eid}"><span class="num">{e(str(v[0]))}</span><span class="dec">{e(v[1])}</span>', ""]
            elif kind == "because": rows[v[0]][1] = f'<span class="because hl" id="{eid}"><em>because</em> {e(v[1])}</span>'
            elif kind == "step": steps.append(f'<div class="step hl" id="{eid}">{e(v)}</div>')
            elif kind == "out": outs.append(f'<div class="outi hl" id="{eid}">{e(v)}</div>')
            else: parts.append(item(eid, kind, v))
            nxt = sc["beats"][bi + 1]["at"] if bi + 1 < len(sc["beats"]) else sc["end"]
            anim.append(f'up("#{eid}", {b["at"] + 0.05:.2f}); hl("#{eid}", {b["at"]:.2f}, {nxt:.2f});')
            body.append(f'<div class="sub" id="sub{si}_{bi}">{e(b["say"])}</div>')
            anim.append(f'sub("#sub{si}_{bi}", {b["at"]:.2f}, {b["at"] + b["secs"] + 0.15:.2f});')
        if rows: parts.append('<div class="rows">' + "".join(a + c + "</div>" for a, c in rows.values()) + "</div>")
        if steps: parts.append('<div class="steps">' + "".join(steps) + "</div>")
        if outs: parts.append('<div class="outs">' + "".join(outs) + "</div>")
        body.append(f'<section class="clip scene" data-start="{sc["start"]:.3f}" data-duration="{sc["end"] - sc["start"]:.3f}" data-track-index="1">{"".join(parts)}</section>')
        if si:
            anim.append(f'tl.set("#ch{si - 1}", {{attr: {{"data-on": 0}}}}, {sc["start"]:.2f}); tl.set("#ch{si}", {{attr: {{"data-on": 1}}}}, {sc["start"]:.2f});')
    end = scenes[-1]["end"]
    return f"""<!doctype html>
<html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=1920, height=1080"><title>{e(doc["title"])}</title>
<script src="https://cdn.jsdelivr.net/npm/gsap@3.15.0/dist/gsap.min.js"></script>
<style>
:root {{ --ground:#0b0f14; --panel:#141b24; --line:#263241; --ink:#eef3f8; --dim:#8a99ab; --accent:#3ad6b4; --guess:#f2b84b; --no:#ff6b6b; }}
* {{ margin:0; padding:0; box-sizing:border-box; }}
html,body {{ width:1920px; height:1080px; overflow:hidden; background:var(--ground); }}
#root {{ width:100%; height:100%; position:relative; font-family:Inter, sans-serif; color:var(--ink); }}
#chap {{ position:absolute; top:36px; left:160px; right:160px; display:flex; gap:10px; font:600 20px Inter, sans-serif; color:var(--dim); z-index:2; }}
#chap span {{ padding:7px 14px; border-radius:999px; border:2px solid var(--line); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; min-width:0; }}
#chap span[data-on="1"] {{ color:var(--ground); background:var(--accent); border-color:var(--accent); }}
.scene {{ position:absolute; inset:0; padding:130px 160px 150px; display:flex; flex-direction:column; gap:28px; }}
.kicker {{ font:700 28px Inter, sans-serif; letter-spacing:.14em; text-transform:uppercase; color:var(--accent); }}
h1 {{ font:900 84px/1.08 Inter, sans-serif; letter-spacing:-.03em; max-width:1550px; }}
h2 {{ font:900 58px/1.1 Inter, sans-serif; letter-spacing:-.02em; }}
.hl {{ outline:3px solid transparent; outline-offset:10px; border-radius:14px; }}
.hl[data-hl="1"] {{ outline-color:var(--accent); }}
.term {{ font:400 46px/1.3 Inter, sans-serif; max-width:1500px; }} .term b {{ color:var(--accent); font-weight:900; margin-right:14px; }}
.flow {{ display:flex; gap:22px; align-items:center; flex-wrap:wrap; }}
.node {{ background:var(--panel); border:2px solid var(--line); border-radius:18px; padding:20px 30px; font:700 38px Inter, sans-serif; }}
.arrow {{ font:700 44px Inter, sans-serif; color:var(--dim); }}
.card {{ background:var(--panel); border:2px solid var(--line); border-radius:22px; padding:26px 38px; }}
.card .label {{ font:700 24px Inter, sans-serif; letter-spacing:.12em; color:var(--dim); margin-bottom:10px; }}
.card .text {{ font:700 40px/1.25 Inter, sans-serif; }}
.rows {{ display:flex; flex-direction:column; }}
.row {{ display:grid; grid-template-columns:60px 600px 1fr; align-items:center; gap:26px; padding:12px 0; border-bottom:2px solid var(--line); }}
.num {{ font:900 40px Inter, sans-serif; color:var(--accent); }}
.dec {{ font:700 36px/1.2 Inter, sans-serif; }}
.because {{ font:400 32px/1.3 Inter, sans-serif; }} .because em {{ font-style:normal; color:var(--dim); margin-right:10px; }}
.steps .step, .outs .outi {{ font:700 50px/1.25 Inter, sans-serif; padding:12px 0; }}
.steps .step::before {{ content:"✓  "; color:var(--accent); }}
.outs .outi::before {{ content:"✗  "; color:var(--no); }}
.q {{ background:var(--panel); border:2px solid var(--guess); border-radius:22px; padding:30px 42px; }}
.q .ask {{ font:700 46px/1.2 Inter, sans-serif; }} .q .g {{ font:400 38px/1.3 Inter, sans-serif; color:var(--guess); margin-top:12px; }}
.code {{ background:#05080c; border:2px solid var(--line); border-radius:18px; padding:28px 36px; font:500 32px/1.45 ui-monospace, "DejaVu Sans Mono", monospace; color:var(--dim); white-space:pre-wrap; }}
.code .cmd {{ color:var(--ink); }}
.sub {{ position:absolute; left:160px; right:160px; bottom:40px; font:500 30px/1.35 Inter, sans-serif; color:var(--ink); text-align:center; opacity:0; z-index:2; text-shadow:0 2px 8px #000; }}
</style></head>
<body>
<div id="root" data-composition-id="main" data-start="0" data-duration="{end:.3f}" data-width="1920" data-height="1080">
<audio id="vo" class="clip" src="assets/voice.wav" data-start="0" data-track-index="9" data-volume="1"></audio>
<nav id="chap">{chapters}</nav>
{chr(10).join(body)}
</div>
<script>
const tl = gsap.timeline({{ paused: true }});
const up = (sel, at) => tl.fromTo(sel, {{opacity:0, y:24}}, {{opacity:1, y:0, duration:0.45, ease:"power3.out"}}, at);
const hl = (sel, on, off) => {{ tl.set(sel, {{attr: {{"data-hl": 1}}}}, on); tl.set(sel, {{attr: {{"data-hl": 0}}}}, off); }};
const sub = (sel, on, off) => {{ tl.set(sel, {{opacity: 1}}, on); tl.set(sel, {{opacity: 0}}, off); }};
{chr(10).join(anim)}
window.__timelines["main"] = tl;
tl.seek(0);
</script></body></html>
"""


def stamp(seconds):
    tenths = round(seconds * 10)
    return f"{tenths // 600}:{tenths % 600 / 10:04.1f}"


def narration(doc, scenes):
    out = [f"# {doc['title']}", ""]
    for i, sc in enumerate(scenes, 1):
        out += [f"## Scene {i}: {sc['kicker']}", ""]
        out += [f"[{stamp(b['at'])}] {b['say']}" for b in sc["beats"]] + [""]
    return "\n".join(out)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("beats", type=pathlib.Path)
    ap.add_argument("--voice", default="af_heart")
    args = ap.parse_args()
    for tool in ("ffmpeg", "npx"):
        if not shutil.which(tool):
            fail(f"{tool} is not installed")
    work = args.beats.resolve().parent
    doc = load_beats(args.beats)
    t0 = time.time()
    scenes = timeline(doc, voice_lines(doc, work, args.voice))
    (work / "assets").mkdir(exist_ok=True)
    mix_voice(scenes, work / "assets/voice.wav")
    (work / "index.html").write_text(page(doc, scenes))
    (work / "narration.md").write_text(narration(doc, scenes))
    t1 = time.time()
    mp4 = work / "same-page.mp4"
    env = {**os.environ, "DO_NOT_TRACK": "1", "HYPERFRAMES_NO_TELEMETRY": "1"}
    subprocess.run(["npx", "--yes", HYPERFRAMES, "render", str(work), "-o", str(mp4), "--fps", "24", "--quiet"],
                   check=True, env=env)
    t2 = time.time()
    stills = work / "stills"
    shutil.rmtree(stills, ignore_errors=True)
    stills.mkdir()
    for i, sc in enumerate(scenes, 1):
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-ss", f"{sc['end'] - 0.6:.2f}", "-i", str(mp4),
                        "-frames:v", "1", "-vf", "scale=1280:-1", str(stills / f"{i:02d}.png")], check=True)
    print(f"video: {mp4} ({scenes[-1]['end']:.0f} s long)")
    print(f"narration: {work / 'narration.md'}; stills: {stills}/ (one per scene)")
    print(f"time: voice and page {t1 - t0:.0f} s, render {t2 - t1:.0f} s")


if __name__ == "__main__":
    main()
