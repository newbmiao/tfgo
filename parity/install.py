"""Check versioned installs from this checkout with a local Go proxy."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

module = "github.com/newbmiao/tfgo"
src = Path(__file__).resolve().parents[1]
cache = Path(subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip())
with tempfile.TemporaryDirectory() as tmp:
    work = Path(tmp)
    proxy = work / "proxy"
    versions = proxy / module / "@v"
    versions.mkdir(parents=True)
    tags = ["v0.1.0", "v0.2.0"]
    (versions / "list").write_text("\n".join(tags) + "\n")
    for tag in tags:
        meta = {"Version": tag, "Time": "2025-01-01T00:00:00Z"}
        (versions / (tag + ".info")).write_text(json.dumps(meta))
        (versions / (tag + ".mod")).write_bytes((src / "go.mod").read_bytes())
        with zipfile.ZipFile(versions / (tag + ".zip"), "w") as archive:
            for name in ("cmd", "internal", "plugins", "testdata", "go.mod", "go.sum", "README.md"):
                item = src / name
                for path in item.rglob("*") if item.is_dir() else [item]:
                    if path.is_file() and not path.is_symlink():
                        archive.write(path, f"{module}@{tag}/{path.relative_to(src).as_posix()}")

    # Check cached dependencies against go.sum. Only the synthetic module
    # versions are private. Never write them to the developer's cache.
    env = dict(os.environ, GOPROXY=proxy.as_uri() + "," + (cache / "cache/download").as_uri(),
               GONOSUMDB=module, GONOPROXY="none", GOWORK="off",
               GOMODCACHE=str(work / "cache"), GOBIN=str(work / "bin"))

    def run(*args, cwd=work):
        return subprocess.check_output(args, text=True, env=env, cwd=cwd)

    deps = work / "deps"
    deps.mkdir()
    for name in ("go.mod", "go.sum"):
        (deps / name).write_bytes((src / name).read_bytes())
    run("go", "mod", "download", cwd=deps)
    cli = work / "bin" / ("tfgo.exe" if os.name == "nt" else "tfgo")
    project = work / "config only"
    (project / "tf/customize").mkdir(parents=True)
    (project / "tf/customize/config.yaml").write_text("schemaVersion: 1\n")
    for version, expected in [("latest", tags[-1]), (tags[0], tags[0])]:
        run("go", "install", f"{module}/cmd/tfgo@{version}")
        assert f"mod\t{module}\t{expected}\t" in run("go", "version", "-m", cli)
        assert run(cli, "version").strip() == f"tfgo {expected}"
        assert "tfgo" in run(cli, "--help")
        assert "configuration OK" in run(cli, "config-check", cwd=project / "tf/customize")
        assert "configuration OK" in run(cli, "--root", project, "config-check")
        print(f"@{version} -> {expected} OK")

    env.update(HOME=str(work), USERPROFILE=str(work))
    run(cli, "use", project)
    assert Path(run(cli, "root").strip()).samefile(project)
    assert Path(run(cli, "--root", deps, "root").strip()).samefile(deps)
    assert Path(run(cli, "root").strip()).samefile(project)
    run(cli, "use", "--unset")
    assert not (work / ".tfgo/config.yaml").exists()
