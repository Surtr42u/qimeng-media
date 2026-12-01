import os, sys, tarfile, subprocess, time

sys.stdout.reconfigure(encoding='utf-8')

ADB_BIN = os.path.expanduser(r"~\AppData\Local\Android\Sdk\platform-tools\adb.exe")
LOCAL_BASE = os.path.expanduser(r"~\Desktop\手机\1\HHH\2  图\2  cos图集")
PHONE_BASE = "/sdcard/1/HHH/2  图/2  cos图集"

AUTHORS = ["𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐", "綠惡魔", "咪娅酱"]

def run_adb(args):
    cmd = [ADB_BIN] + args
    res = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding='utf-8')
    if res.returncode != 0 and "daemon" not in res.stderr.lower():
        print(f"[!] ADB 提示: {res.stderr.strip()}")
    return res.stdout.strip()

print("======================================================================")
print("             三大推特博主全量媒体库 -> 安卓真机 镜像同步推送           ")
print("======================================================================")

# 1. 检测设备
devs = run_adb(["devices", "-l"])
lines = [l for l in devs.splitlines() if l.strip() and not l.startswith("*") and "attached" not in l]
if not lines:
    print("[!] 错误：未检测到已连接的 Android 手机设备！")
    sys.exit(1)
print(f"[+] 目标手机在线: {lines[0]}\n")

# 2. 依次同步三位博主
for author in AUTHORS:
    local_dir = os.path.join(LOCAL_BASE, author)
    if not os.path.isdir(local_dir):
        print(f"[!] 本地目录不存在，跳过: {local_dir}")
        continue
    
    local_files = []
    for root, _, files in os.walk(local_dir):
        for f in files:
            if not f.startswith('.'):
                local_files.append(os.path.join(root, f))
    
    print(f"[*] --------------------------------------------------")
    print(f"[*] 正在为 【{author}】 执行全量高速镜像推送...")
    print(f"    - 本地文件总数: {len(local_files)} 个")
    
    # 本地打包 tar
    tar_name = f"sync_{abs(hash(author)) % 100000}.tar"
    local_tar = os.path.join(LOCAL_BASE, tar_name)
    
    t0 = time.time()
    with tarfile.open(local_tar, "w", format=tarfile.GNU_FORMAT, encoding="utf-8") as tar:
        tar.add(local_dir, arcname=author)
    
    tar_size_mb = os.path.getsize(local_tar) / 1024 / 1024
    print(f"    - 本地打包完成: {tar_size_mb:.2f} MB (耗时 {time.time()-t0:.1f}s)")
    
    # 推送到手机临时存储
    remote_tar = f"/sdcard/{tar_name}"
    print(f"    - 正在高速推送到手机: {remote_tar} ...")
    t1 = time.time()
    run_adb(["push", local_tar, remote_tar])
    print(f"    - 推送完成 (耗时 {time.time()-t1:.1f}s)")
    
    # 手机端清空旧目录并解包（实现无残留纯净镜像）
    print(f"    - 正在手机端解包覆盖并清理临时缓存...")
    remote_cmd = (
        f"rm -rf '{PHONE_BASE}/{author}' && "
        f"mkdir -p '{PHONE_BASE}' && "
        f"tar -xf {remote_tar} -C '{PHONE_BASE}/' && "
        f"rm -f {remote_tar}"
    )
    run_adb(["shell", remote_cmd])
    
    # 清理本地临时 tar
    if os.path.exists(local_tar):
        os.remove(local_tar)
    
    # 触发相册广播（分批高效触发）
    print(f"    - 正在触发 Android 相册即时广播刷新 (MEDIA_SCANNER) ...")
    scan_cmd = (
        f"for f in '{PHONE_BASE}/{author}'/*/*; do "
        f"am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d \"file://$f\" >/dev/null 2>&1; "
        f"done"
    )
    run_adb(["shell", scan_cmd])
    
    # 校验手机端文件数
    remote_count = run_adb(["shell", f"find '{PHONE_BASE}/{author}' -type f | wc -l"])
    print(f"[√] 【{author}】 同步成功！手机端实际文件数: {remote_count} (电脑端: {len(local_files)})")

print("\n======================================================================")
print("[√] 全部三位博主已 100% 极速同步至手机相册！")
print("======================================================================")
