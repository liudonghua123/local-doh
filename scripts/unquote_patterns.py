import io

# /tmp/patterns.txt contains Go-quoted strings, one per line:
# 	"(^|\\.)app\\.goo\\.gl$",
# Convert to raw regex, one per line, for docs/domains.regex.txt.
import os, tempfile

path = os.path.join(tempfile.gettempdir(), "patterns.txt")
src = open(path, encoding="utf-8").read()
lines = [l.strip() for l in src.splitlines() if l.strip()]
out = []
for l in lines:
    assert l.startswith('"') and l.endswith('",'), repr(l)
    s = l[1:-2]
    s = s.replace("\\\\", "\\")
    out.append(s)
with open("docs/domains.regex.txt", "w", encoding="utf-8", newline="\n") as f:
    f.write("\n".join(out) + "\n")
print("wrote", len(out))
