#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
set -- pkg/proto/pb_msg/msg.proto pkg/proto/pb_msg/msg_body.proto \
 pkg/proto/pb_mq/mq.proto pkg/proto/pb_mq/funding.proto pkg/proto/pb_mq/command.proto pkg/proto/dto_msg/msg.proto
protoc -I . -I pkg/proto --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark "$@"
python3 - "$@" <<'PY'
from pathlib import Path
import re
import sys

for source in sys.argv[1:]:
 p = Path(source).with_suffix('.pb.go')
 s = p.read_text()
 def field(m):
  comments, decl, tags = m.groups()
  if not re.search(r'json:"', tags): return m[0]
  name = re.search(r'json:"([^",]+)', tags)[1]
  tags = re.sub(r'json:"[^"]*"', '', tags).strip()
  if '// gateway: true' in comments:
   tags += ' json:"-" form:"-"'
  else:
   string = ',string' if re.search(r'\b(?:u?int64)\s+`?$', decl) and ('// json: string' in comments or name.endswith(('_id','_uid','_seq')) or name == 'uid') else ''
   tags += f' json:"{name}{string}" form:"{name}"'
  for key in ('binding', 'gorm'):
   rule = re.search(r'// '+key+r': ([^\n]+)', comments)
   if rule: tags += f' {key}:"{rule[1]}"'
  return comments + decl + tags + '`'
 s = re.sub(r'((?:\t//[^\n]*\n)*)(\t\w+\s+[^\n`]+`)([^`]+)`', field, s)
 p.write_text(s)
PY
for source do
 gofmt -w "${source%.proto}.pb.go"
done

# Each generator owns its protobuf inputs and field tags.
sh scripts/proto/conversation.sh
sh scripts/proto/social.sh
sh scripts/proto/event.sh
