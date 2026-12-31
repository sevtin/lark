#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark \
  pkg/proto/dto_user/user.proto pkg/proto/pb_user/user.proto
python3 - <<'PY'
from pathlib import Path
import re

for directory in ('dto_user', 'pb_user'):
    path = Path('pkg/proto') / directory / 'user.pb.go'
    source = path.read_text()
    # Field annotations survive protoc generation and are applied to the tags
    # on the following exported Go field. Re-running this script is deterministic.
    pattern = r'((?:\t//[^\n]*\n)+)(\t\w+\s+[^\n`]+`)([^`]+)(`)'
    def annotate(match):
        comments, declaration, tags, end = match.groups()
        for key in ('binding', 'gorm', 'json'):
            annotation = re.search(r'// '+key+r': ([^\n]+)', comments)
            if annotation:
                tags = re.sub(r'\s*'+key+r':"[^"]*"', '', tags)
                tags += ' '+key+':"'+annotation[1]+'"'
        if '// gateway: true' in comments:
            tags = re.sub(r'json:"[^"]*"', 'json:"-"', tags)
        return comments + declaration + tags + end
    source = re.sub(pattern, annotate, source)
    source = re.sub(r'json:"(\w+),omitempty"', lambda m: 'json:"'+m[1]+(',string' if m[1] in ('uid', 'session_id') else '')+',omitempty"', source)
    if directory == 'pb_user':
        source = re.sub(r'json:"(\w+)([^"]*)"', lambda m: m[0]+' form:"'+m[1]+'"', source)
        source = re.sub(r'json:"-"', 'json:"-" form:"-"', source)
    source = re.sub(r'type (\w+) struct \{.*?\n\}', lambda m: m[0] if m[1].endswith('Req') else m[0].replace(',omitempty"', '"'), source, flags=re.S)
    path.write_text(source)
PY
gofmt -w pkg/proto/pb_user pkg/proto/dto_user
