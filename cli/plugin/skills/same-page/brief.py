# /// script
# requires-python = ">=3.10,<3.13"
# dependencies = ["kokoro-onnx==0.6.1", "soundfile==0.14.0", "pyyaml==6.0.3"]
# ///
"""Make the same-page brief from a beat file. See brief.md for the beat file.

Usage: python3 brief.py <folder>/beats.json [--video [--by-scene] [--voice af_heart]]
       python3 brief.py <folder>/beats.json --say-lines

With no option, it writes same-page.html next to the beat file: a page with no
outside files. --video needs a 'say' line in each beat, and uv
(uv run --script brief.py ... --video), ffmpeg and Node. It writes
same-page.mp4, narration.md (each spoken line with its time), stills/ (one
frame at the end of each scene), and the parts it built them from. A rerun
voices only the lines that changed. The video has one MP4 chapter marker per
kicker. The video is 1920x1080. When
same_page.hyperframes in .solidtrace.yml names a HyperFrames package (a patched
copy, for example), the video is rendered with it; otherwise with HyperFrames
from npm. The value is a package folder, or a gs:// or https:// URL of an
npm pack tarball, with its sha256 in same_page.hyperframes_sha256; the script
installs the tarball once into ~/.cache/same-page.
--by-scene renders each scene as its own clip and keeps the clips, so a
rerun renders only the scenes that changed. --say-lines prints the spoken lines,
numbered, and stops.

A code beat whose lines start with '+', '-' or '@@' is a diff: its added lines
show in green and its removed lines in red.
"""
import argparse, hashlib, html, io, json, os, pathlib, re, shutil, subprocess, sys, tarfile, time, urllib.request

HYPERFRAMES = "hyperframes@0.10.15"
RENDER_ARGS = ["--fps", "24", "--resolution", "landscape"]
BEAT_GAP, HOLD, TAIL = 0.35, 2.0, 0.5
MODEL_FILES = {
    "kokoro-v1.0.onnx": (325_532_387, "7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5"),
    "voices-v1.0.bin": (28_214_398, "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d"),
}
MODEL_URL = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/"
GSAP_NPM = "https://registry.npmjs.org/gsap/-/gsap-3.15.0.tgz"
GSAP_SHA = "92bb9a96476f983d212a2bc4f54c889039c1696dd4461d40a736860938570fbb"
SHOW_KINDS = {"h1": str, "h2": str, "term": list, "flow": list, "card": list, "decision": list,
              "because": list, "step": str, "out": str, "question": list, "code": list, "diagram": dict}
e = html.escape


def fail(msg):
    sys.exit(f"brief.py: {msg}")


def load_beats(path, need_say):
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
            if need_say and (not isinstance(b.get("say"), str) or not b["say"].strip()):
                fail(f"{where}: the video needs a 'say' line")
            if not isinstance(show, dict) or len(show) != 1:
                fail(f"{where}: 'show' must have exactly one of {', '.join(SHOW_KINDS)}")
            (kind, value), = show.items()
            if kind not in SHOW_KINDS or not isinstance(value, SHOW_KINDS[kind]):
                fail(f"{where}: unknown kind or wrong value for '{kind}'")
            if kind in ("term", "card", "decision", "because", "question") and len(value) != 2:
                fail(f"{where}: '{kind}' takes two items")
            if kind == "diagram":
                check_diagram(value, where)
            if kind == "decision":
                decisions.add((si, value[0]))
            if kind == "because" and (si, value[0]) not in decisions:
                fail(f"{where}: 'because' {value[0]} comes before its decision in this scene")
    return doc


MARKS = (["gap"], ["new"])
LEGEND = {"gap": "Red, dashed: missing today", "new": "Green, dashed: new in this PR"}
MARK_CLASS = {"gap": "gap", "new": "prnew"}  # not "new": the step script sets that class on the parts of each step


def check_diagram(d, where):
    nodes, edges = d.get("nodes"), d.get("edges")
    if not isinstance(nodes, list) or not 3 <= len(nodes) <= 12 or not all(isinstance(n, list) and (len(n) == 3 or n[3:] in MARKS) for n in nodes):
        fail(f"{where}: 'diagram' needs 3 to 12 nodes, each [id, label, note], or with a fourth item \"gap\" or \"new\"")
    ids = [n[0] for n in nodes]
    if len(set(ids)) != len(ids):
        fail(f"{where}: two diagram nodes have one id")
    if not isinstance(edges, list) or not edges or not all(isinstance(x, list) and (len(x) == 3 or x[3:] in MARKS) and x[0] in ids and x[1] in ids and x[0] != x[1] for x in edges):
        fail(f"{where}: each diagram edge is [from id, to id, label], or with a fourth item \"gap\" or \"new\", with two ids of its nodes")
    if any(len(x[2]) > 24 for x in edges):
        fail(f"{where}: a diagram edge label has more than 24 characters")


def diagram_svg(d, uid, steps=None):
    """Rows from top to bottom. An edge to the next row is a straight line. An edge that skips a row
    goes round the boxes in a lane at the left, and an edge back up goes round in a lane at the right.
    With steps (diagrams that each hold the parts of the one before, d the last), it draws one figure
    in the layout of the last step, and each part shows from the step that adds it."""
    steps = steps or [d]
    mark = {n[0]: n[3] for st in steps for n in st["nodes"] if n[3:]} | {tuple(x[:3]): x[3] for st in steps for x in st["edges"] if x[3:]}
    since, latest, step_notes, seen, edges = {}, {}, [], {}, []
    for k, st in enumerate(steps):
        step_notes.append([n[:3] for n in st["nodes"] if seen.get(n[0]) != n[2]])
        for n in st["nodes"]:
            since.setdefault(n[0], k)
            seen[n[0]] = n[2]
            latest[n[0]] = n[:3]
        for x in st["edges"]:
            if tuple(x[:3]) not in since:
                since[tuple(x[:3])] = k
                edges.append(x[:3])
    nodes = [latest[n[0]] for n in d["nodes"]] + [n for nid, n in latest.items() if nid not in {m[0] for m in d["nodes"]}]
    stepped = len(steps) > 1
    def attrs(key, cls):
        cls += f" {MARK_CLASS[mark[key]]}" if key in mark else ""
        return f'class="{cls}"' + (f' data-step="{since[key]}"' if stepped else "")
    order = {n[0]: i for i, n in enumerate(nodes)}
    fwd = [x for x in edges if order[x[1]] > order[x[0]]]
    layer = {n[0]: 0 for n in nodes}
    for _ in nodes:
        for a, b, _l in fwd:
            layer[b] = max(layer[b], layer[a] + 1)
    for nid, _l, _n in reversed(nodes):
        kids = [layer[b] for a, b, _x in fwd if a == nid]
        if kids and not any(b == nid for _a, b, _x in fwd):
            layer[nid] = min(kids) - 1
    rows, place = {}, {}
    for n in nodes:
        rows.setdefault(layer[n[0]], []).append(n[0])
    for r in sorted(rows):
        first = rows[r]
        def mean_parent(k):
            ps = [place[a] for a, b, _x in fwd if b == first[k] and a in place]
            return sum(ps) / len(ps) if ps else (k + .5) / len(first)
        ids = rows[r] = [first[k] for k in sorted(range(len(first)), key=mean_parent)]
        for k, nid in enumerate(ids):
            place[nid] = (k + .5) / len(ids)
    routed = [x for x in edges if layer[x[1]] != layer[x[0]] + 1]
    left = [x for x in routed if order[x[1]] > order[x[0]]]
    right = [x for x in routed if x not in left]
    NW, BW, BH, GAPY, LANE = 760, 190, 58, 80, 18
    lg = 20 + LANE * len(left) if left else 0
    rg = 20 + LANE * len(right) if right else 0
    W, top = lg + NW + rg, GAPY / 2 + 30
    pos = {nid: (lg + place[nid] * NW, top + layer[nid] * (BH + GAPY)) for nid in place}
    height = top + len(rows) * (BH + GAPY) - GAPY + GAPY / 2 + 30
    straight = [x for x in edges if x not in routed]
    arrive = {}
    for b in {x[1] for x in straight}:
        into = sorted((x for x in straight if x[1] == b), key=lambda x: pos[x[0]][0])
        for k, x in enumerate(into):
            arrive[tuple(x)] = pos[b][0] + (k - (len(into) - 1) / 2) * min(30, BW / 2 / len(into))
    gap_use = {}
    def gap_y(y):
        k = gap_use[y] = gap_use.get(y, 0) + 1
        return y + (k // 2) * 10 * (1 if k % 2 else -1)
    out = []
    for a, b, label in edges:
        (x1, y1), (x2, y2) = pos[a], pos[b]
        if (a, b, label) in map(tuple, routed):
            side = left if [a, b, label] in left else right
            i = side.index([a, b, label])
            lane = lg - 20 - LANE * i if side is left else lg + NW + 20 + LANE * i
            g1, g2 = gap_y(y1 + BH + GAPY / 2), gap_y(y2 - GAPY / 2)
            sx, tx = x1 + (BW / 3 if side is right else -BW / 3), x2 + (BW / 3 if side is right else -BW / 3)
            path = f"M{sx:.0f},{y1 + BH} V{g1:.0f} H{lane:.0f} V{g2:.0f} H{tx:.0f} V{y2 - 6:.0f}"
            lx, ly = (lane + tx) / 2, g2 - 5
        else:
            x2 = arrive[(a, b, label)]
            path = f"M{x1:.0f},{y1 + BH} L{x2:.0f},{y2 - 6}"
            lx, ly = (x1 + x2) / 2, (y1 + BH + y2) / 2 + 4
        out.append(f'<g {attrs((a, b, label), f"e e-{e(a)} e-{e(b)}")}><path d="{path}" marker-end="url(#ah{uid})"/>'
                   f'<text x="{lx:.0f}" y="{ly:.0f}" text-anchor="middle">{e(label)}</text></g>')
    for nid, label, _note in nodes:
        x, y = pos[nid]
        lines, cur = [], ""
        for w in label.split():
            if len(cur) + len(w) + 1 > 22 and cur:
                lines.append(cur); cur = w
            else:
                cur = f"{cur} {w}".strip()
        lines.append(cur)
        ty = y + BH / 2 - (len(lines) - 1) * 8 + 5
        text = "".join(f'<tspan x="{x:.0f}" y="{ty + j * 16:.0f}">{e(s)}</tspan>' for j, s in enumerate(lines[:3]))
        out.append(f'<g {attrs(nid, "n")} data-id="{e(nid)}" tabindex="0"><rect x="{x - BW / 2:.0f}" y="{y:.0f}" width="{BW}" height="{BH}" rx="10"/>'
                   f'<text text-anchor="middle">{text}</text></g>')
    def note_list(ns, k=None):
        lead = '<li class="added">New in this step:</li>' if k else ""
        step = f' data-step="{k}"' if k is not None else ""
        return f'<ul class="dg-notes"{step}>{lead}' + "".join(f'<li data-id="{e(nid)}"><b>{e(label)}</b> {e(note)}</li>' for nid, label, note in ns) + "</ul>"
    notes = "".join(note_list(ns, k) for k, ns in enumerate(step_notes)) if stepped else note_list(nodes)
    legend = ""
    for kind, text in LEGEND.items():
        keys = [k for k, v in mark.items() if v == kind]
        if keys:
            step = f' data-step="{min(since[k] for k in keys)}"' if stepped else ""
            legend += f'<p class="dg-legend"{step}><span class="{MARK_CLASS[kind]}"></span> {text}</p>'
    controls = (f'<div class="dg-steps"><button type="button" data-go="-1">Back</button> <span>Step 1 of {len(steps)}</span> '
                '<button type="button" data-go="1">Next</button></div>') if stepped else ""
    return (f'<figure class="dg" id="dg{uid}"{f" data-steps={len(steps)}" if stepped else ""}><svg viewBox="0 0 {W:.0f} {height:.0f}" role="img">'
            f'<defs><marker id="ah{uid}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">'
            f'<path d="M0,0 L10,5 L0,10 z"/></marker></defs>{"".join(out)}</svg>'
            f'{controls}{legend}{notes}</figure>')


DIAGRAM_CSS = """
.dg { margin:0; } .dg svg { width:100%; height:auto; display:block; }
.dg rect { fill:var(--panel); stroke:var(--line); stroke-width:2; }
.dg .n { cursor:pointer; } .dg .n text { fill:currentColor; font-size:14px; font-weight:600; }
.dg .e path { fill:none; stroke:var(--dim); stroke-width:1.6; } .dg marker path { fill:var(--dim); }
.dg .e path { stroke-linejoin:round; }
.dg .e text { fill:var(--dim); font-size:12px; paint-order:stroke; stroke:var(--bg); stroke-width:7px; stroke-linejoin:round; }
.dg .n.new rect { stroke:var(--accent); stroke-width:3; stroke-dasharray:6 3; } .dg .e.new path { stroke:var(--accent); }
.dg .gap rect { stroke:var(--no); stroke-dasharray:5 4; } .dg .e.gap path { stroke:var(--no); stroke-dasharray:5 4; } .dg .e.gap text { fill:var(--no); }
.dg .prnew rect { stroke:var(--add); stroke-dasharray:5 4; } .dg .e.prnew path { stroke:var(--add); stroke-dasharray:5 4; } .dg .e.prnew text { fill:var(--add); }
.dg [data-step].later, .dg ul.later { display:none; }
.dg-steps { display:flex; gap:10px; align-items:center; justify-content:center; font-size:14px; color:var(--dim); margin:6px 0 4px; }
.dg-steps button { font:inherit; color:var(--fg); background:var(--panel); border:1px solid var(--line); border-radius:8px; padding:4px 14px; cursor:pointer; }
.dg-steps button:disabled { opacity:.4; cursor:default; }
.dg-legend { font-size:13px; color:var(--dim); margin:6px 0 0; } .dg-legend span { display:inline-block; width:22px; border-top:2px dashed var(--no); vertical-align:middle; } .dg-legend span.prnew { border-top-color:var(--add); }
.dg-notes li.added { list-style:none; margin-left:-18px; color:var(--accent); font-weight:700; }
.dg .on rect { stroke:var(--accent); stroke-width:3; } .dg .e.on path { stroke:var(--accent); stroke-width:2.4; }
.dg-notes { margin:10px 0 0; padding-left:18px; font-size:15px; } .dg-notes li { margin:3px 0; border-radius:6px; }
.dg-notes li.on { background:color-mix(in srgb, var(--accent) 18%, transparent); }
"""

DIAGRAM_JS = """<script>
document.querySelectorAll(".dg").forEach(fig => {
  const n = +fig.dataset.steps || 0;
  if (n) {
    let at = 0;
    const show = k => {
      at = Math.max(0, Math.min(n - 1, k));
      fig.querySelectorAll("[data-step]").forEach(el => {
        const s = +el.dataset.step;
        el.classList.toggle("later", el.tagName === "UL" ? s !== at : s > at);
        if (el.tagName !== "UL") el.classList.toggle("new", at > 0 && s === at);
      });
      fig.querySelector(".dg-steps span").textContent = `Step ${at + 1} of ${n}`;
      fig.querySelectorAll(".dg-steps button").forEach(b => b.disabled = at + +b.dataset.go < 0 || at + +b.dataset.go >= n);
    };
    fig.querySelectorAll(".dg-steps button").forEach(b => b.addEventListener("click", () => show(at + +b.dataset.go)));
    show(0);
  }
  const pick = id => fig.querySelectorAll(".n, .e, li").forEach(el =>
    el.classList.toggle("on", el.dataset.id === id || el.classList.contains("e-" + id)));
  fig.querySelectorAll(".n, li").forEach(el => {
    el.addEventListener("click", () => pick(el.dataset.id));
    el.addEventListener("keydown", ev => { if (ev.key === "Enter") pick(el.dataset.id); });
  });
});
</script>"""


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


def same_page_setting(key):
    """same_page.<key> in the nearest .solidtrace.yml at or above this folder that sets it, so that a
    submodule finds its superproject's file. Returns the value and the folder of that file, or None."""
    import yaml
    here = pathlib.Path.cwd()
    for conf in (d / ".solidtrace.yml" for d in (here, *here.parents)):
        if conf.is_file():
            value = ((yaml.safe_load(conf.read_text()) or {}).get("same_page") or {}).get(key)
            if value:
                return value, conf.parent
    return None


def gsap_source():
    """same_page.gsap: a gs:// or https:// URL of gsap.min.js, or npm."""
    found = same_page_setting("gsap")
    if not found:
        fail("no .solidtrace.yml at or above this folder gives same_page.gsap. Follow 'GSAP' in video.md.")
    return found[0]


def hyperframes_command():
    """The command that runs HyperFrames: the package that same_page.hyperframes names (a patched copy, for
    example), or else HYPERFRAMES from npm. The value is a package folder, relative to its .solidtrace.yml,
    or a gs:// or https:// URL of an npm pack tarball (see hyperframes_tarball). The file is shared in a
    repository, so a machine without that folder, or without access to the URL, falls back to npm."""
    npm = ["npx", "--yes", HYPERFRAMES]
    found = same_page_setting("hyperframes")
    if not found:
        return npm
    value, folder = found
    if value.startswith(("gs://", "https://")):
        package = hyperframes_tarball(value)
        if package is None:
            return npm
    else:
        package = (folder / pathlib.Path(value).expanduser()).resolve()
        if not (package / "bin/hyperframes.mjs").is_file():
            print(f"brief.py: same_page.hyperframes is {value!r}, but {package}/bin/hyperframes.mjs does not "
                  f"exist on this machine; rendering with {HYPERFRAMES} from npm", file=sys.stderr)
            return npm
    version = json.loads((package / "package.json").read_text()).get("version")
    if version != HYPERFRAMES.split("@")[1]:
        fail(f"same_page.hyperframes is {value!r}: it is HyperFrames {version}, and this script needs {HYPERFRAMES}")
    return ["node", str(package / "bin/hyperframes.mjs")]


def hyperframes_tarball(url):
    """The HyperFrames package from the npm pack tarball at url, checked by same_page.hyperframes_sha256 and
    installed with its dependencies (for this machine) into ~/.cache/same-page/hyperframes-<sha>/. The
    install goes into a temporary folder that is renamed when it is complete, so a half-done install is never
    used. Returns None, with a warning, when the download or the install fails."""
    found = same_page_setting("hyperframes_sha256")
    if not found:
        fail(f"same_page.hyperframes is {url!r}: give the tarball's sha256 in same_page.hyperframes_sha256")
    sha = str(found[0]).lower()
    cache = pathlib.Path.home() / f".cache/same-page/hyperframes-{sha[:16]}"
    package = cache / "node_modules/hyperframes"
    if (package / "bin/hyperframes.mjs").is_file():
        return package

    def warn(why):
        print(f"brief.py: same_page.hyperframes is {url!r}, but {why}; rendering with {HYPERFRAMES} from npm",
              file=sys.stderr)

    try:
        if url.startswith("gs://"):
            got = subprocess.run(["gcloud", "storage", "cat", url], capture_output=True)
            if got.returncode:
                return warn(f"gcloud storage cat failed: {got.stderr.decode().strip()}")
            tgz = got.stdout
        else:
            with urllib.request.urlopen(url) as resp:
                tgz = resp.read()
    except OSError as e:
        return warn(f"the download failed: {e}")
    if hashlib.sha256(tgz).hexdigest() != sha:
        fail(f"{url}: the tarball's sha256 is not same_page.hyperframes_sha256")
    tmp = cache.with_name(f"{cache.name}.tmp-{os.getpid()}")
    shutil.rmtree(tmp, ignore_errors=True)
    tmp.mkdir(parents=True)
    name = url.rsplit("/", 1)[-1] or "hyperframes.tgz"
    (tmp / name).write_bytes(tgz)
    (tmp / "package.json").write_text('{"private": true}\n')  # so that npm installs here, not in a parent folder
    try:
        got = subprocess.run(["npm", "install", "--no-save", "--no-audit", "--no-fund", "--ignore-scripts", f"./{name}"],
                             cwd=tmp, capture_output=True)
    except OSError as e:
        got = subprocess.CompletedProcess([], 1, b"", str(e).encode())
    if got.returncode or not (tmp / "node_modules/hyperframes/bin/hyperframes.mjs").is_file():
        shutil.rmtree(tmp, ignore_errors=True)
        return warn(f"npm install of the tarball failed: {got.stderr.decode().strip()[-500:]}")
    if not (package / "bin/hyperframes.mjs").is_file():
        shutil.rmtree(cache, ignore_errors=True)
    try:
        tmp.rename(cache)
    except OSError:  # another run renamed its install first
        shutil.rmtree(tmp, ignore_errors=True)
    return package


def gsap_js():
    """GSAP 3.15.0 from the source of .solidtrace.yml, checked by sha256 and kept in the cache."""
    dest = pathlib.Path.home() / ".cache/same-page/gsap-3.15.0.min.js"
    if dest.is_file() and hashlib.sha256(dest.read_bytes()).hexdigest() == GSAP_SHA:
        return dest.read_text()
    source = gsap_source()
    if source == "npm":
        with urllib.request.urlopen(GSAP_NPM) as resp, tarfile.open(fileobj=io.BytesIO(resp.read())) as tar:
            js = tar.extractfile("package/dist/gsap.min.js").read()
    elif source.startswith("gs://"):
        got = subprocess.run(["gcloud", "storage", "cat", source], capture_output=True)
        if got.returncode:
            fail(f"gcloud storage cat {source}: {got.stderr.decode().strip()}")
        js = got.stdout
    elif source.startswith("https://"):
        with urllib.request.urlopen(source) as resp:
            js = resp.read()
    else:
        fail(f"same_page.gsap is {source!r}: give a gs:// or https:// URL, or npm")
    if hashlib.sha256(js).hexdigest() != GSAP_SHA:
        fail(f"{source}: the file is not gsap.min.js 3.15.0 (its sha256 does not match)")
    dest.parent.mkdir(parents=True, exist_ok=True)
    dest.write_bytes(js)
    return js.decode()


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
    if kind == "diagram": return f'<div class="hl dgv" id="{eid}">{diagram_svg(v, eid)}</div>'
    if kind == "code":
        if any(x.startswith(("+", "-", "@@")) for x in v):
            def cl(x):
                c = "add" if x.startswith("+") else "del" if x.startswith("-") else "hunk" if x.startswith("@") else "ctx"
                return f'<span class="{c}">{e(x) or " "}</span>'
            return f'<pre class="code diff hl" id="{eid}">' + "".join(cl(x) for x in v) + "</pre>"
        return f'<pre class="code hl" id="{eid}">' + "\n".join(f'<span class="cmd">{e(x)}</span>' if x.startswith("$ ") else e(x) for x in v) + "</pre>"
    raise AssertionError(kind)


def page(doc, scenes, gsap, kickers=None):
    """kickers: all the kickers of the video, when scenes is one scene of it (--by-scene)."""
    body, anim = [], []
    uk = kickers or list(dict.fromkeys(sc["kicker"] for sc in scenes))
    on = uk.index(scenes[0]["kicker"])
    chapters = "".join(f'<span id="ch{i}" data-on="{int(i == on)}">{e(k)}</span>' for i, k in enumerate(uk))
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
            anim.append(f'tl.set("#chap span", {{attr: {{"data-on": 0}}}}, {sc["start"]:.2f}); tl.set("#ch{uk.index(sc["kicker"])}", {{attr: {{"data-on": 1}}}}, {sc["start"]:.2f});')
    end = scenes[-1]["end"]
    return f"""<!doctype html>
<html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=1920, height=1080"><title>{e(doc["title"])}</title>
<script>{gsap}</script>
<style>
:root {{ --ground:#0b0f14; --panel:#141b24; --line:#263241; --ink:#eef3f8; --dim:#8a99ab; --accent:#3ad6b4; --guess:#f2b84b; --no:#ff6b6b; --add:#7ee2a8; }}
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
.code.diff {{ font-size:25px; line-height:1.5; padding:22px 0; white-space:pre; overflow:hidden; }}
.code.diff span {{ display:block; padding:0 30px; }}
.code.diff .add {{ background:#12261e; color:#7ee2a8; }} .code.diff .del {{ background:#2d1215; color:#ffa198; }}
.code.diff .hunk {{ color:#8a99ab; background:#121d2f; }} .code.diff .ctx {{ color:#c9d4df; }}
{DIAGRAM_CSS}
.dgv {{ max-width:1300px; }} .dgv .dg-notes {{ display:none; }} .dgv svg {{ max-height:760px; width:auto; max-width:100%; }} .dgv .e text {{ stroke:var(--ground); }}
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


def brief_item(kind, v):
    if kind == "h1": return f'<p class="big">{e(v)}</p>'
    if kind == "h2": return f'<h3>{e(v)}</h3>'
    if kind == "term": return f'<p class="term"><b>{e(v[0])}</b> {e(v[1])}</p>'
    if kind == "flow": return '<div class="flow">' + '<i>→</i>'.join(f"<span>{e(x)}</span>" for x in v) + "</div>"
    if kind == "card": return f'<div class="card"><div class="label">{e(v[0])}</div><div>{e(v[1])}</div></div>'
    if kind == "code": return "<pre>" + "\n".join(f"<b>{e(x)}</b>" if x.startswith("$ ") else e(x) for x in v) + "</pre>"
    if kind == "step": return f'<div class="step">{e(v)}</div>'
    if kind == "out": return f'<div class="out">{e(v)}</div>'
    if kind == "question": return f'<div class="q"><b>{e(v[0])}</b><div class="g">{e(v[1])}</div></div>'
    if kind == "diagram": return diagram_svg(v, hashlib.sha1(json.dumps(v).encode()).hexdigest()[:8])
    raise AssertionError(kind)


def brief_page(doc):
    merged = []
    for sc in doc["scenes"]:
        name = re.sub(r" \(\d+ of \d+\)$", "", sc["kicker"])
        if merged and merged[-1][0] == name:
            merged[-1][1].extend(b for b in sc["beats"] if "h2" not in b["show"])
        else:
            merged.append((name, list(sc["beats"])))
    nav, sections = [], []
    for i, (name, beats) in enumerate(merged, 1):
        nav.append(f'<a href="#s{i}">{e(name)}</a>')
        parts, rows, run = [], {}, []
        def end_run():
            if run:
                parts.append(f'<div class="beat">{diagram_svg(run[-1], hashlib.sha1(json.dumps(run).encode()).hexdigest()[:8], run)}</div>')
                run.clear()
        for b in beats:
            (kind, v), = b["show"].items()
            if kind == "diagram":
                if run and not {n[0] for n in run[-1]["nodes"]} <= {n[0] for n in v["nodes"]}:
                    end_run()
                run.append(v)
                continue
            end_run()
            if kind == "decision":
                rows[v[0]] = row = {"n": v[0], "dec": v[1], "because": ""}
                parts.append(row)
            elif kind == "because":
                rows[v[0]]["because"] = v[1]
            elif not (kind == "h1" and v == doc["title"]):
                parts.append(f'<div class="beat">{brief_item(kind, v)}</div>')
        end_run()
        html_parts = []
        for part in parts:
            if isinstance(part, dict):
                because = f'<div class="because"><em>because</em> {e(part["because"])}</div>' if part["because"] else ""
                html_parts.append(f'<div class="beat row"><span class="num">{e(str(part["n"]))}</span><div><b>{e(part["dec"])}</b>{because}</div></div>')
            else:
                html_parts.append(part)
        if not html_parts:
            continue
        sections.append(f'<section id="s{i}"><div class="kicker">{e(name)}</div>{"".join(html_parts)}</section>')
    script = DIAGRAM_JS if any('class="dg"' in s for s in sections) else ""
    return f"""<!doctype html>
<html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{e(doc["title"])}</title>
<style>
:root {{ --bg:#f6f8fa; --fg:#0e1620; --dim:#5a6878; --line:#d8e0e8; --panel:#ffffff; --accent:#0b7d66; --guess:#9a6400; --no:#c0392b; --add:#1a7f37; color-scheme:light dark; }}
@media (prefers-color-scheme: dark) {{ :root {{ --bg:#0b0f14; --fg:#eef3f8; --dim:#8a99ab; --line:#263241; --panel:#141b24; --accent:#3ad6b4; --guess:#f2b84b; --no:#ff6b6b; --add:#7ee2a8; }} }}
* {{ box-sizing:border-box; }}
body {{ margin:0; background:var(--bg); color:var(--fg); font:17px/1.55 system-ui, sans-serif; }}
main {{ max-width:860px; margin:0 auto; padding:24px 16px 64px; }}
h1 {{ font-size:clamp(26px, 4vw, 36px); line-height:1.15; margin:8px 0 4px; }}
.lede {{ color:var(--dim); margin:0 0 16px; }}
nav {{ position:sticky; top:0; z-index:1; background:var(--bg); display:flex; flex-wrap:wrap; gap:6px; padding:10px 0; border-bottom:1px solid var(--line); }}
nav a {{ color:var(--dim); text-decoration:none; font-size:13px; border:1px solid var(--line); border-radius:999px; padding:3px 10px; }}
section {{ padding:28px 0 8px; border-bottom:1px solid var(--line); scroll-margin-top:52px; }}
.kicker {{ font-size:13px; font-weight:700; letter-spacing:.12em; text-transform:uppercase; color:var(--accent); margin-bottom:12px; }}
.beat {{ margin:0 0 18px; }}
.big {{ font-size:24px; font-weight:800; margin:0; }}
h3 {{ font-size:20px; margin:0; }}
.term {{ margin:0; font-size:18px; }} .term b {{ color:var(--accent); margin-right:6px; }}
.flow {{ display:flex; flex-wrap:wrap; gap:8px; align-items:center; }}
.flow span {{ background:var(--panel); border:1px solid var(--line); border-radius:10px; padding:6px 12px; font-weight:600; }}
.flow i {{ color:var(--dim); font-style:normal; }}
.card {{ background:var(--panel); border:1px solid var(--line); border-radius:12px; padding:14px 18px; font-weight:600; font-size:18px; }}
.card .label {{ font-size:12px; letter-spacing:.12em; color:var(--dim); margin-bottom:4px; }}
pre {{ background:#05080c; color:#9fb0c2; border-radius:12px; padding:14px 18px; overflow-x:auto; font-size:14px; margin:0; white-space:pre-wrap; }}
pre b {{ color:#eef3f8; font-weight:500; }}
.row {{ display:grid; grid-template-columns:32px minmax(0, 1fr); gap:10px; border-top:1px solid var(--line); padding-top:12px; }}
.num {{ font-weight:900; font-size:20px; color:var(--accent); }}
.row b {{ font-size:18px; }}
.because {{ margin-top:4px; }} .because em {{ font-style:normal; color:var(--dim); margin-right:6px; }}
.step::before {{ content:"✓ "; color:var(--accent); font-weight:900; }}
.out::before {{ content:"✗ "; color:var(--no); font-weight:900; }}
.step, .out {{ font-weight:600; font-size:18px; }}
.q {{ background:var(--panel); border:1px solid var(--guess); border-radius:12px; padding:14px 18px; }}
.q .g {{ color:var(--guess); margin-top:4px; }}
{DIAGRAM_CSS}</style></head>
<body><main>
<h1>{e(doc["title"])}</h1>
<p class="lede">{e(doc.get("lede", "What I understood of the work, before it starts. Read each part, then confirm it, or correct any item."))}</p>
<nav>{"".join(nav)}</nav>
{chr(10).join(sections)}
</main>{script}</body></html>
"""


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
    ap.add_argument("--video", action="store_true")
    ap.add_argument("--by-scene", action="store_true", help="render each scene as its own clip, reuse unchanged clips, join them")
    ap.add_argument("--say-lines", action="store_true", help="print the spoken lines, numbered, and stop")
    ap.add_argument("--out", type=pathlib.Path, help="the page to write (default: same-page.html next to the beat file)")
    args = ap.parse_args()
    if args.say_lines:
        doc = load_beats(args.beats, need_say=True)
        lines = [b["say"] for sc in doc["scenes"] for b in sc["beats"]]
        print("\n".join(f"{n}. {say}" for n, say in enumerate(lines, 1)))
        return
    doc = load_beats(args.beats, need_say=args.video)
    out = args.out or args.beats.resolve().parent / "same-page.html"
    out.write_text(brief_page(doc))
    print(f"page: {out}")
    if not args.video:
        return
    for tool in ("ffmpeg", "npx"):
        if not shutil.which(tool):
            fail(f"{tool} is not installed")
    gsap = gsap_js()
    work = args.beats.resolve().parent
    t0 = time.time()
    scenes = timeline(doc, voice_lines(doc, work, args.voice))
    (work / "assets").mkdir(exist_ok=True)
    mix_voice(scenes, work / "assets/voice.wav")
    (work / "index.html").write_text(page(doc, scenes, gsap))
    (work / "narration.md").write_text(narration(doc, scenes))
    t1 = time.time()
    if args.by_scene:
        render_by_scene(doc, scenes, gsap, work, t0, t1)
        return
    mp4 = work / "same-page.mp4"
    env = {**os.environ, "DO_NOT_TRACK": "1", "HYPERFRAMES_NO_TELEMETRY": "1"}
    subprocess.run([*hyperframes_command(), "render", str(work), "-o", str(mp4), *RENDER_ARGS, "--quiet"],
                   check=True, env=env)
    add_chapters(mp4, scenes)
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


def add_chapters(mp4, scenes):
    """Write one MP4 chapter marker per kicker, so players list and seek the chapters."""
    starts = []
    for sc in scenes:
        if not starts or starts[-1][0] != sc["kicker"]:
            starts.append((sc["kicker"], sc["start"]))
    meta = [";FFMETADATA1"]
    for i, (k, st) in enumerate(starts):
        end = starts[i + 1][1] if i + 1 < len(starts) else scenes[-1]["end"]
        meta += ["[CHAPTER]", "TIMEBASE=1/1000", f"START={int(st * 1000)}", f"END={int(end * 1000)}", f"title={k}"]
    meta_file, tmp = mp4.with_suffix(".chapters.txt"), mp4.with_suffix(".tmp.mp4")
    meta_file.write_text("\n".join(meta) + "\n")
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", str(mp4), "-i", str(meta_file), "-map", "0",
                    "-map_metadata", "1", "-map_chapters", "1", "-c", "copy", str(tmp)], check=True)
    tmp.replace(mp4)


def render_by_scene(doc, scenes, gsap, work, t0, t1):
    """Render each scene as its own clip, keyed by its page and its voice, so a rerun renders only
    the scenes that changed; then join the clips without encoding them again."""
    uk = list(dict.fromkeys(sc["kicker"] for sc in scenes))
    cache = work / "clips"
    cache.mkdir(exist_ok=True)
    env = {**os.environ, "DO_NOT_TRACK": "1", "HYPERFRAMES_NO_TELEMETRY": "1"}
    hyperframes = hyperframes_command()
    clips, rendered = [], 0
    for i, sc in enumerate(scenes, 1):
        shift = sc["start"]
        local = {**sc, "start": 0.0, "end": sc["end"] - shift,
                 "beats": [{**b, "at": b["at"] - shift} for b in sc["beats"]]}
        markup = page(doc, [local], gsap, uk)
        wav_key = "".join(hashlib.sha1(pathlib.Path(b["wav"]).read_bytes()).hexdigest() for b in local["beats"])
        key = hashlib.sha1((markup + wav_key + f"{local['end']:.3f}" + " ".join(RENDER_ARGS)).encode()).hexdigest()[:16]
        clip = cache / f"{key}.mp4"
        if not clip.is_file():
            d = work / "scene-work" / f"{i:02d}"
            shutil.rmtree(d, ignore_errors=True)
            (d / "assets").mkdir(parents=True)
            mix_voice([local], d / "assets/voice.wav")
            (d / "index.html").write_text(markup)
            subprocess.run([*hyperframes, "render", str(d), "-o", str(clip), *RENDER_ARGS, "--quiet"],
                           check=True, env=env)
            rendered += 1
        clips.append(clip)
    t2 = time.time()
    lst = work / "clips.txt"
    lst.write_text("".join(f"file '{c}'\n" for c in clips))
    mp4 = work / "same-page.mp4"
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", str(lst), "-c", "copy", str(mp4)], check=True)
    add_chapters(mp4, scenes)
    stills = work / "stills"
    shutil.rmtree(stills, ignore_errors=True)
    stills.mkdir()
    for i, (sc, c) in enumerate(zip(scenes, clips), 1):
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-sseof", "-0.6", "-i", str(c), "-frames:v", "1",
                        "-vf", "scale=1280:-1", str(stills / f"{i:02d}.png")], check=True)
    print(f"video: {mp4} ({scenes[-1]['end']:.0f} s long)")
    print(f"scenes: {rendered} rendered, {len(scenes) - rendered} reused")
    print(f"time: voice and page {t1 - t0:.0f} s, render {t2 - t1:.0f} s, join {time.time() - t2:.0f} s")


if __name__ == "__main__":
    main()
