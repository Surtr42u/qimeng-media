import json
import os
import glob
import sys
import re

sys.stdout.reconfigure(encoding='utf-8')

worker_ids = [
    "d16b57d1-2fdd-4054-a4ae-f907fdd396f9",
    "4402602d-cbf7-4a1a-8bf7-e88cbd248991",
    "4576efda-8d7a-4892-bca1-487adec93add",
    "ffca17fe-2d1b-4f5a-a0a6-0186321c79e3",
    "376828ac-ffd8-4960-872c-db374b0ed775",
    "b1873541-d845-4391-b2dc-8e5b4eefe6f4",
    "918d3737-2547-4e1c-9e91-dbe09870169a",
    "d5120887-979a-44a8-a01d-4d5e4ad4474d",
    "b23c7e40-4219-4f6b-806c-0edeb069b5d5",
    "94755473-8483-48a8-b68f-3c91eff47779"
]

all_findings = {}

for wid in worker_ids:
    tp = os.path.join(os.path.expanduser(r"~\.gemini\antigravity\brain"), wid, ".system_generated", "logs", "transcript.jsonl")
    if not os.path.exists(tp):
        continue
    with open(tp, "r", encoding="utf-8", errors="ignore") as f:
        for line in f:
            d = json.loads(line)
            # Check thinking
            thinking = d.get("thinking", "")
            content = d.get("content", "")
            combined = thinking + "\n" + content
            
            # Check for JSON objects
            for m in re.finditer(r'\{[^{}]*\}', combined):
                chunk = m.group(0)
                try:
                    obj = json.loads(chunk)
                    if isinstance(obj, dict):
                        for k, v in obj.items():
                            if re.match(r'^\d{4}-\d{2}-\d{2}$', k) and isinstance(v, str):
                                all_findings[k] = v
                                print(f"[{wid[:8]}] JSON Mapped: {k} -> {v}")
                except Exception:
                    pass

print(f"\nTotal mappings recovered: {len(all_findings)}")
with open("recovered_mappings.json", "w", encoding="utf-8") as f:
    json.dump(all_findings, f, ensure_ascii=False, indent=2)
