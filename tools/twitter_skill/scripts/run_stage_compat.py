"""兼容入口：跳过 gallery-dl 的 x-client-transaction-id 生成后调用 batch_archiver。

当前 gallery-dl 1.32.17 无法从 X 首页提取新的前端密钥，导致
"Failed to extract 'ondemand.s.…a.js' key" 并在请求前中止。X 的
GraphQL 接口在没有该请求头时仍可正常返回（本机已验证），因此本入口只在
内存中把 TwitterAPI._transaction_id 置空，不改动已安装的 gallery-dl，
也不改动 batch_archiver 的归档逻辑。参数与 batch_archiver.py 完全一致。
"""
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from gallery_dl.extractor.twitter import TwitterAPI

TwitterAPI._transaction_id = lambda self, url, method="GET": None

from archive_common import configure_console
from batch_archiver import main

if __name__ == "__main__":
    configure_console()
    raise SystemExit(main())
