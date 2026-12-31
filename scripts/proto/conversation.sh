#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc -I . --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark pkg/proto/pb_conversation/conversation.proto pkg/proto/pb_conversation/cache.proto
python3 - <<'PY'
from pathlib import Path
import re
for directory in ('pb_conversation',):
 for p in (Path('pkg/proto') / directory).glob('*.pb.go'):
  if p.name.endswith('_grpc.pb.go'): continue
  s = p.read_text()
  def field(m):
   comments, decl, tags = m.groups()
   if not re.search(r'json:"', tags): return m[0]
   name = re.search(r'json:"([^",]+)', tags)[1]
   tags = re.sub(r'json:"[^"]*"', '', tags).strip()
   if '// gateway: true' in comments:
    tags += ' json:"-" form:"-"'
   else:
    string = ',string' if re.search(r'\b(?:u?int64)\s+`?$', decl) and ('// json: string' in comments or name.endswith(('_id','_uid','_seq')) or name in ('uid', 'seq')) else ''
    tags += f' json:"{name}{string}" form:"{name}"'
   rule = re.search(r'// binding: ([^\n]+)', comments)
   if rule: tags += f' binding:"{rule[1]}"'
   return comments + decl + tags + '`'
  s = re.sub(r'((?:\t//[^\n]*\n)*)(\t\w+\s+[^\n`]+`)([^`]+)`', field, s)
  p.write_text(s)
PY
gofmt -w pkg/proto/pb_conversation
