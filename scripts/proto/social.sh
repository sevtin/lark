#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc -I . --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark \
 pkg/proto/dto_friend/friend.proto pkg/proto/dto_group/group.proto \
 pkg/proto/pb_friend/friend.proto pkg/proto/pb_group/group.proto
python3 - <<'PY'
from pathlib import Path
import re
for directory in ('dto_friend','dto_group','pb_friend','pb_group'):
 for p in (Path('pkg/proto')/directory).glob('*.pb.go'):
  if p.name.endswith('_grpc.pb.go'): continue
  def field(m):
   comments,decl,tags=m.groups()
   match=re.search(r'json:"([^",]+)',tags)
   if not match:return m[0]
   name=match[1]
   tags=re.sub(r'\s*json:"[^"]*"','',tags)
   if '// gateway: true' in comments:tags+=' json:"-" form:"-"'
   else:
    string=',string' if re.search(r'\b\*?(?:u?int64)\s+`$',decl) and (name.endswith(('_id','_uid','_seq','_ver')) or name in ('uid','ver')) else ''
    tags+=f' json:"{name}{string}" form:"{name}"'
   for key in ('binding','gorm'):
    rule=re.search(r'// '+key+r': ([^\n]+)',comments)
    if rule:tags+=f' {key}:"{rule[1]}"'
   return comments+decl+tags+'`'
  s=re.sub(r'((?:\t//[^\n]*\n)*)(\t\w+\s+[^\n`]+`)([^`]+)`',field,p.read_text())
  p.write_text(s)
PY
gofmt -w pkg/proto/dto_friend pkg/proto/dto_group pkg/proto/pb_friend pkg/proto/pb_group
