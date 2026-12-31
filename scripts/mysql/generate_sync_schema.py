"""把同步表定义嵌入可由 MySQL 客户端或 Go 驱动独立执行的两份初始化脚本。"""
import argparse
from pathlib import Path

ROOT = Path(__file__).resolve().parent
SOURCE = ROOT / "schema_conversation_sync.sql"
TARGETS = (ROOT / "schema_conversation.sql", ROOT / "schema_message.sql")
BEGIN = f"-- BEGIN GENERATED {SOURCE.name}\n"
END = f"-- END GENERATED {SOURCE.name}\n"


def render(script: str, schema: str) -> str:
    if script.count(BEGIN) != 1 or script.count(END) != 1:
        raise ValueError("同步表生成区间缺失或重复")
    prefix, block = script.split(BEGIN)
    _, suffix = block.split(END)
    return prefix + BEGIN + schema.rstrip() + "\n" + END + suffix


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="仅检查生成内容")
    args = parser.parse_args()
    schema = SOURCE.read_text(encoding="utf-8")
    for target in TARGETS:
        current = target.read_text(encoding="utf-8")
        updated = render(current, schema)
        if current == updated:
            continue
        if args.check:
            parser.error(f"{target.name} 同步表定义已过期，请运行 python3 scripts/mysql/generate_sync_schema.py")
        target.write_text(updated, encoding="utf-8")


if __name__ == "__main__":
    main()
