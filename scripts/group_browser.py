"""Exercise the built UI against the existing two-HTTPS-peer Go test fixture.
Requires the frontend build and a local Playwright installation with both engines.
The test overlay is temporary and never modifies the backend checkout.
"""
import json
from pathlib import Path
import subprocess
import tempfile

backend = Path(__file__).resolve().parents[1] / "backend"
source = backend / "internal/api/profile_groups_test.go"
text = source.read_text(encoding="utf-8")
marker = 'if reader.do("GET", path, nil, nil)'
assert text.count(marker) == 1
hook = """
    mux:=http.NewServeMux()
    mux.Handle("/api/",manager.srv.Handler())
    mux.Handle("/assets/",http.FileServer(http.Dir("../webui/dist")))
    mux.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){http.ServeFile(w,r,"../webui/dist/index.html")})
    web:=httptest.NewServer(mux)
    defer web.Close()
    data,_:=json.Marshal([]string{web.URL,ownerPassword})
    cmd:=exec.CommandContext(t.Context(),"node","../../../scripts/group-browser.cjs")
    cmd.Stdin=bytes.NewReader(data)
    out,err:=cmd.CombinedOutput()
    t.Log(string(out))
    if err!=nil{t.Fatal(err)}
"""
text = text.replace(marker, hook + marker).replace("import (", 'import ("os/exec";"bytes";', 1)
with tempfile.TemporaryDirectory() as tmp:
    overlay = Path(tmp) / "overlay.json"
    replacement = Path(tmp) / "browser_test.go"
    replacement.write_text(text, encoding="utf-8")
    overlay.write_text(json.dumps({"Replace": {str(source): str(replacement)}}), encoding="utf-8")
    subprocess.run(["go", "test", "-overlay", str(overlay), "-v", "-count=1", "-timeout=3m",
                    "-run", "^TestFleetProfileGroups$", "./internal/api"], cwd=backend, check=True)
