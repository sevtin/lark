#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc -I . --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark \
 pkg/proto/dto_wallet/wallet.proto pkg/proto/dto_red/red.proto \
 pkg/proto/pb_wallet/wallet.proto pkg/proto/pb_red/red.proto
python3 - <<'PY'
from pathlib import Path
import re
for directory in ('dto_wallet','dto_red','pb_wallet','pb_red'):
 for p in (Path('pkg/proto')/directory).glob('*.pb.go'):
  if p.name.endswith('_grpc.pb.go'): continue
  def field(m):
   comments,decl,tags=m.groups()
   match=re.search(r'json:"([^",]+)',tags)
   if not match:return m[0]
   name=match[1]
   tags=re.sub(r'\s*json:"[^"]*"','',tags)
   if '// gateway: true' in comments or '// internal: true' in comments:tags+=' json:"-" form:"-"'
   else:
    string=',string' if '// json: string' in comments or re.search(r'\b\*?(?:u?int64)\s+`$',decl) and (name.endswith(('_id','_uid','_seq','_ver')) or name in ('uid','ver','next_id','before_id')) else ''
    tags+=f' json:"{name}{string}" form:"{name}"'
   for key in ('binding','gorm'):
    rule=re.search(r'// '+key+r': ([^\n]+)',comments)
    if rule:tags+=f' {key}:"{rule[1]}"'
   return comments+decl+tags+'`'
  p.write_text(re.sub(r'((?:\t//[^\n]*\n)*)(\t\w+\s+[^\n`]+`)([^`]+)`',field,p.read_text()))
PY
gofmt -w pkg/proto/dto_wallet pkg/proto/dto_red pkg/proto/pb_wallet pkg/proto/pb_red
