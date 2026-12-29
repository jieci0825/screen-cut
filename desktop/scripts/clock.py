"""独立的指定窗口录制样本。只绘制合成画面，不读取屏幕。"""

from time import perf_counter
import tkinter as tk


WIDTH = 960
HEIGHT = 540
root = tk.Tk()
root.title("Screen Cut Clock")
root.resizable(False, False)
left = max(40, (root.winfo_screenwidth() - WIDTH) // 2)
top = max(80, (root.winfo_screenheight() - HEIGHT) // 2)
root.geometry(f"{WIDTH}x{HEIGHT}+{left}+{top}")
canvas = tk.Canvas(root, width=WIDTH, height=HEIGHT, bg="#142036", highlightthickness=0)
canvas.pack()
canvas.create_text(480, 75, text="SCREEN CUT     /     WINDOW CLOCK", fill="#b4c7e0", font=("Helvetica", 18))
clock = canvas.create_text(480, 174, text="00.000", fill="white", font=("Courier", 74, "bold"))
canvas.create_rectangle(48, 245, 912, 336, fill="#233451", outline="")
marker = canvas.create_rectangle(48, 245, 72, 336, fill="#108cff", outline="")
canvas.create_text(480, 403, text="0 – 3 s     ·     3 – 9 s     ·     9 – 10 s     ·     10 – 12 s",
                   fill="#cedbf0", font=("Courier", 18))
hint = canvas.create_text(480, 462, text="Press Space to start", fill="white", font=("Helvetica", 20))

# 遮挡层是单独的系统窗口，原片中不应出现品红色。
cover = tk.Toplevel(root)
cover.withdraw()
cover.title("Screen Cut Cover")
if root.tk.call("tk", "windowingsystem") != "aqua":
    cover.overrideredirect(True)
cover.configure(bg="#ff00ff")
started = None
samples = []


def tick():
    """按单调时钟绘制十秒移动样本，再保持两秒完全静止。"""
    global started
    # 目标继续绘制，第三秒到第九秒只改变覆盖窗口的可见性。
    elapsed = perf_counter() - started
    if 3 <= elapsed < 9 and not cover.winfo_ismapped():
        x = max(0, canvas.winfo_rootx() - 40)
        y = max(0, canvas.winfo_rooty() - 80)
        cover.geometry(f"{WIDTH + 80}x{HEIGHT + 120}+{x}+{y}")
        cover.deiconify()
        # macOS 的 Tk 在窗口映射前设置置顶可能无效，遮挡层会落在时钟后面。
        cover.attributes("-topmost", True)
        cover.lift(root)
    if elapsed >= 9 and cover.winfo_ismapped():
        cover.withdraw()

    # 蓝块中心每秒移动 84 个逻辑像素，供离线脚本判定画面是否真的更新。
    if elapsed < 10:
        x = 60 + 84 * elapsed
        canvas.coords(marker, x - 12, 245, x + 12, 336)
        canvas.itemconfigure(clock, text=f"{elapsed:06.3f}")
        if 3.5 <= elapsed < 8.5:
            samples.append(elapsed)
        root.after(16, tick)
    elif elapsed < 12:
        root.after(50, tick)
    else:
        # 输出源程序的绘制频率，便于区分目标停绘和录制停顿。
        gap = max((b - a for a, b in zip(samples, samples[1:])), default=0)
        print(f"源窗口遮挡段绘制 {len(samples) / 5:.1f} 次/秒，最长间隔 {gap * 1000:.1f} ms", flush=True)
        started = None
        canvas.itemconfigure(hint, text="Done   ·   Stop recording")


def start(_event):
    """仅在用户按空格后启动，便于先在宿主中确认录制。"""
    global started
    # 每轮重新计算遮挡层位置并清空采样。
    if started is not None:
        return
    samples.clear()
    canvas.itemconfigure(hint, text="Window capture   ·   0123456789   ·   AaBbCc")
    started = perf_counter()
    tick()


root.bind("<space>", start)
root.mainloop()
