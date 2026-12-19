// Windows PowerShell 5.1 compiles this observer only for -Interactive -Screenshots.
// The caller verifies the WixStdBA process and theme. Never copy pixels from the desktop.
using System;
using System.Drawing;
using System.Drawing.Imaging;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;

public static class SetupWindow017 {
    [StructLayout(LayoutKind.Sequential)]
    struct Rect { public int Left, Top, Right, Bottom; }
    [DllImport("user32.dll")] static extern IntPtr GetDlgItem(IntPtr parent, int id);
    [DllImport("user32.dll")] static extern IntPtr GetWindow(IntPtr window, int flag);
    [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] static extern int GetWindowThreadProcessId(IntPtr window, out int pid);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr window);
    [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr window, out Rect bounds);
    [DllImport("user32.dll")] static extern IntPtr SetThreadDpiAwarenessContext(IntPtr context);
    [DllImport("user32.dll")] static extern bool PrintWindow(IntPtr window, IntPtr dc, uint flags);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    static extern IntPtr SendMessageTimeout(IntPtr window, int msg, IntPtr size, StringBuilder text,
        uint flags, uint timeout, out IntPtr result);

    // WiX 5.0.2 WIXSTDBA_CONTROL IDs, based at 0x8000. Error text is never requested.
    public static bool FailureLink(IntPtr window) {
        return IsWindowVisible(GetDlgItem(window, 0x8017));
    }

    static string Page(IntPtr window, int expectedPid) {
        int pid;
        if (window == IntPtr.Zero || GetForegroundWindow() != window ||
            GetWindowThreadProcessId(window, out pid) == 0 || pid != expectedPid ||
            FailureLink(window) || IsWindowVisible(GetDlgItem(window, 0x8018))) return null;

        string page = null;
        bool warning = false;
        var text = new StringBuilder(160);
        // Inspect only direct, visible controls. Return fixed names, never their contents.
        IntPtr child = GetWindow(window, 5); // GW_CHILD
        for (int i = 0; child != IntPtr.Zero && i < 80; ++i, child = GetWindow(child, 2)) {
            if (!IsWindowVisible(child)) continue;
            IntPtr count;
            text.Length = 0;
            if (SendMessageTimeout(child, 13, (IntPtr)text.Capacity, text, 2, 100, out count) == IntPtr.Zero)
                return null; // WM_GETTEXT, SMTO_ABORTIFHUNG
            switch (text.ToString()) {
                case "Set up Splitway": page = "install"; break;
                case "Update Splitway": page = "update"; break;
                case "Repair or uninstall Splitway": page = "manage"; break;
                case "Uninstall Splitway?": page = "remove"; break;
                case "This deletes data for everyone on this PC and cannot be undone.": warning = true; break;
                case "Splitway is installed": page = "installed"; break;
                case "Splitway has been updated": page = "updated"; break;
                case "Splitway has been uninstalled": page = "removed"; break;
            }
        }
        if (page == null && IsWindowVisible(GetDlgItem(window, 0x8012))) return "progress";
        if (warning && (page == "manage" || page == "remove")) return page + "-warning";
        return page;
    }

    static byte[] Render(IntPtr window, int pid, string page) {
        IntPtr old = SetThreadDpiAwarenessContext((IntPtr)(-4)); // per-monitor v2
        try {
            Rect bounds;
            if (Page(window, pid) != page || !GetWindowRect(window, out bounds)) return null;
            int width = bounds.Right - bounds.Left, height = bounds.Bottom - bounds.Top;
            if (width < 400 || height < 240 || width > 2000 || height > 1500) return null;
            using (var bitmap = new Bitmap(width, height, PixelFormat.Format24bppRgb)) {
                using (var g = Graphics.FromImage(bitmap)) {
                    var dc = g.GetHdc();
                    try { if (!PrintWindow(window, dc, 0)) return null; }
                    finally { g.ReleaseHdc(dc); }
                }
                if (Page(window, pid) != page) return null; // discard a changing window
                using (var buffer = new MemoryStream()) {
                    bitmap.Save(buffer, ImageFormat.Png);
                    return buffer.Length >= 3000 ? buffer.ToArray() : null;
                }
            }
        } finally { if (old != IntPtr.Zero) SetThreadDpiAwarenessContext(old); }
    }

    public static string Capture(IntPtr window, int pid, string output, out bool repairVisible) {
        repairVisible = false;
        string page = Page(window, pid);
        if (page == null || File.Exists(Path.Combine(output, page + ".png"))) return null;
        // WIXSTDBA_CONTROL_REPAIR_BUTTON in WiX 5.0.2.
        repairVisible = IsWindowVisible(GetDlgItem(window, 0x8004));
        // Bound PrintWindow for a closing or unresponsive installer.
        var task = Task.Factory.StartNew(() => Render(window, pid, page));
        if (!task.Wait(2000)) throw new TimeoutException();
        if (task.Result == null) return null;
        using (var file = new FileStream(Path.Combine(output, page + ".png"), FileMode.CreateNew))
            file.Write(task.Result, 0, task.Result.Length);
        return page;
    }
}
