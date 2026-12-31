#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc -I . --go_out=. --go_opt=module=lark pkg/proto/pb_event/event.proto pkg/proto/pb_mq/event.proto
python3 - <<'PY'
from pathlib import Path
import re

path = Path('pkg/proto/pb_event/event.pb.go')

def field(match):
    decl, tags = match.groups()
    name = re.search(r'json:"([^",]+)', tags)[1]
    scalar_id = re.search(r'\buint64\s+`$', decl) and (
        name.endswith(('_id', '_uid', '_seq')) or name == 'uid'
    )
    suffix = ',string' if scalar_id else ''
    tags = re.sub(r'json:"[^"]*"', f'json:"{name}{suffix}"', tags)
    return decl + tags + '`'

source = re.sub(r'(\t\w+\s+[^\n`]+`)([^`]*json:"[^`]+)`', field, path.read_text())
path.write_text(source)
PY
gofmt -w pkg/proto/pb_event/event.pb.go
