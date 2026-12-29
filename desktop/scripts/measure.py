"""离线读取 clock.py 的短原片，计算遮挡期间的实际画面更新。"""

from pathlib import Path
from statistics import median
import re
import subprocess
import sys


def frames(path):
    """提取每帧蓝块所在的水平色带，并保留原始显示时间。"""
    # 只使用项目锁定的 FFmpeg，不在测量前补帧或改变时间戳。
    system = "windows" if sys.platform == "win32" else "darwin"
    name = "ffmpeg.exe" if system == "windows" else "ffmpeg"
    resources = Path(__file__).resolve().parents[1] / "resources"
    binary = next(resources.glob(f"{system}-*/bin/{name}"), None)
    if not binary:
        raise SystemExit("请在 desktop 下先执行 bun run prepare:media")
    result = subprocess.run([
        str(binary), "-nostdin", "-hide_banner", "-i", str(path.resolve()), "-map", "0:v:0",
        "-vf", "crop=iw:8:0:ih*0.53,scale=960:2,format=rgb24,showinfo",
        # 沿用原片时间基，避免可变帧率下相邻两帧被舍入到同一时间戳。
        "-fps_mode", "passthrough", "-enc_time_base", "demux",
        "-frames:v", "1800", "-f", "rawvideo", "pipe:1",
    ], capture_output=True, check=True)
    timestamps = re.findall(rb"\bpts_time:\s*([-+\d.eE]+)", result.stderr)
    stride = 960 * 2 * 3
    if not timestamps or len(result.stdout) != stride * len(timestamps):
        raise SystemExit("无法匹配帧数据与时间戳，请使用完整的合成时钟原片。")

    # 色块中心映射回样本时间。色带出现大面积品红时单独计数。
    for index, pts in enumerate(timestamps):
        start = index * stride
        row = result.stdout[start:start + stride // 2]
        blue = []
        magenta = 0
        for x, (r, g, b) in enumerate(zip(row[0::3], row[1::3], row[2::3])):
            if r < 80 and 85 < g < 200 and b > 210:
                blue.append(x)
            if r > 190 and g < 75 and b > 190:
                magenta += 1
        position = round(median(blue)) if len(blue) > 10 else None
        yield float(pts), position, magenta > 200


def measure(path):
    """从未遮挡的动态区间估计时钟起点，再统计中间五秒。"""
    # 避开两个遮挡边缘和启动前停留在零点的画面。
    samples = list(frames(path))
    offsets = [pts - (x - 60) / 84 for pts, x, _ in samples if x is not None and 145 <= x < 230]
    if not offsets:
        raise SystemExit("未找到时钟第 1 至 2 秒的蓝块，无法对齐样本。")
    origin = median(offsets)
    start, end = origin + 3.5, origin + 8.5
    if samples[-1][0] < end:
        raise SystemExit("录屏未覆盖整个测量区间。")

    # 相邻相同位置只计一次，窗口静止或漏帧造成的间隔包括区间两端。
    changes = []
    previous = None
    for pts, x, _ in samples:
        if x is not None and start <= pts < end and x != previous:
            changes.append(pts)
        if x is not None:
            previous = x
    boundaries = [start, *changes, end]
    longest = max(b - a for a, b in zip(boundaries, boundaries[1:]))
    print(f"时钟零点约在原片 {origin:.3f} 秒，遮挡段有效更新 {len(changes) / 5:.1f} 次/秒")
    print(f"最长更新间隔 {longest * 1000:.1f} ms，色带检出品红遮挡层 {sum(m for _, _, m in samples)} 帧")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("用法：python3 scripts/measure.py 原片.mp4")
    measure(Path(sys.argv[1]))
