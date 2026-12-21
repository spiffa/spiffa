# click-through.ps1 -Program SETUP -Arguments ARGS [-Choose first]: clicks through an installer's window as a user does
# who takes what it offers, or with -Choose first the first choice where it offers two, and prints what each page and
# message said. It runs on a desktop of its own, so that nothing shows on the user's screen. Anything that does not end
# within -Seconds is ended, by its process, and fails. For hooks-test.sh.
param([string]$Program, [string]$Arguments, [string]$Choose = 'offered', [int]$Seconds = 180)
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;

public static class ClickThrough {
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  struct StartupInfo {
    public int cb; public string reserved, desktop, title;
    public int x, y, xSize, ySize, xChars, yChars, fill, flags;
    public short show, reserved2; public IntPtr reserved3, input, output, error;
  }
  [StructLayout(LayoutKind.Sequential)]
  struct ProcessInfo { public IntPtr process, thread; public int processId, threadId; }
  delegate bool OnWindow(IntPtr window, IntPtr data);

  [DllImport("user32", CharSet = CharSet.Unicode, SetLastError = true)] static extern IntPtr CreateDesktop(string name, IntPtr device, IntPtr mode, int flags, uint access, IntPtr security);
  [DllImport("user32")] static extern bool CloseDesktop(IntPtr desktop);
  [DllImport("user32", SetLastError = true)] static extern bool SetThreadDesktop(IntPtr desktop);
  [DllImport("user32")] static extern bool EnumDesktopWindows(IntPtr desktop, OnWindow on, IntPtr data);
  [DllImport("user32")] static extern bool EnumChildWindows(IntPtr window, OnWindow on, IntPtr data);
  [DllImport("user32")] static extern bool IsWindowVisible(IntPtr window);
  [DllImport("user32")] static extern bool IsWindowEnabled(IntPtr window);
  [DllImport("user32")] static extern IntPtr GetDlgItem(IntPtr window, int id);
  [DllImport("user32")] static extern int GetWindowThreadProcessId(IntPtr window, out int process);
  [DllImport("user32", CharSet = CharSet.Unicode)] static extern int GetClassName(IntPtr window, StringBuilder name, int size);
  [DllImport("user32", CharSet = CharSet.Unicode)] static extern IntPtr SendMessage(IntPtr window, int message, IntPtr w, StringBuilder l);
  [DllImport("user32", CharSet = CharSet.Unicode, EntryPoint = "FindWindowExW")] static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string type, string title);
  [DllImport("user32")] static extern bool PostMessage(IntPtr window, int message, IntPtr w, IntPtr l);
  [DllImport("user32", EntryPoint = "GetWindowLongW")] static extern int GetWindowLong(IntPtr window, int index);
  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)] static extern bool CreateProcess(string program, StringBuilder line, IntPtr a, IntPtr b, bool inherit, int flags, IntPtr environment, string folder, ref StartupInfo start, out ProcessInfo process);
  [DllImport("kernel32")] static extern int WaitForSingleObject(IntPtr handle, int milliseconds);
  [DllImport("kernel32")] static extern bool GetExitCodeProcess(IntPtr process, out int code);
  [DllImport("kernel32")] static extern bool CloseHandle(IntPtr handle);

  const int WM_GETTEXT = 0x0D, WM_COMMAND = 0x111, WM_CLOSE = 0x10, BM_GETCHECK = 0xF0, BM_CLICK = 0xF5;

  static string Text(IntPtr window) {
    var text = new StringBuilder(2048);
    SendMessage(window, WM_GETTEXT, (IntPtr)text.Capacity, text);
    return text.ToString().Replace("\r", "").Replace("\n", " ").Trim();
  }
  static string Type(IntPtr window) { var name = new StringBuilder(64); GetClassName(window, name, 64); return name.ToString(); }
  static List<IntPtr> Children(IntPtr window) {
    var all = new List<IntPtr>();
    EnumChildWindows(window, (child, data) => { if (IsWindowVisible(child)) all.Add(child); return true; }, IntPtr.Zero);
    return all;
  }
  static bool IsRadio(IntPtr window) { int kind = GetWindowLong(window, -16) & 0xF; return Type(window) == "Button" && (kind == 4 || kind == 9); }
  static bool IsOn(IntPtr window) { return SendMessage(window, BM_GETCHECK, IntPtr.Zero, null) == (IntPtr)1; }

  // Says what the dialog shows and goes on from it: from a page by its Next, whatever that is called.
  static void Pass(IntPtr dialog, IntPtr page, bool first) {
    if (page == IntPtr.Zero) {
      foreach (var child in Children(dialog)) if (Type(child) == "Static" && Text(child) != "") Console.WriteLine("message: " + Text(child));
      PostMessage(dialog, WM_CLOSE, IntPtr.Zero, IntPtr.Zero);
      return;
    }
    var radios = new List<IntPtr>();
    foreach (var child in Children(page)) {
      if (IsRadio(child)) radios.Add(child);
      else if (Type(child) == "Static" && Text(child) != "") Console.WriteLine("page: " + Text(child));
    }
    foreach (var radio in radios) Console.WriteLine((IsOn(radio) ? "offered: " : "other: ") + Text(radio));
    if (first && radios.Count > 0) SendMessage(radios[0], BM_CLICK, IntPtr.Zero, null);
    PostMessage(dialog, WM_COMMAND, (IntPtr)1, GetDlgItem(dialog, 1));
  }

  public static int Run(string program, string arguments, bool first, int seconds) {
    string name = "click-through-" + System.Diagnostics.Process.GetCurrentProcess().Id;
    IntPtr desktop = CreateDesktop(name, IntPtr.Zero, IntPtr.Zero, 0, 0x1FF, IntPtr.Zero);
    if (desktop == IntPtr.Zero) throw new Win32Exception();
    int code = -1;
    Exception failed = null;
    // a thread of its own, as one with windows cannot change its desktop
    var thread = new Thread(() => {
      try {
        if (!SetThreadDesktop(desktop)) throw new Win32Exception();
        var start = new StartupInfo { desktop = name };
        start.cb = Marshal.SizeOf(start);
        ProcessInfo process;
        if (!CreateProcess(program, new StringBuilder("\"" + program + "\" " + arguments), IntPtr.Zero, IntPtr.Zero, false, 0, IntPtr.Zero, null, ref start, out process)) throw new Win32Exception();
        var passed = new HashSet<IntPtr>();
        var until = DateTime.UtcNow.AddSeconds(seconds);
        while (WaitForSingleObject(process.process, 200) != 0) {
          var dialogs = new List<IntPtr>();
          EnumDesktopWindows(desktop, (window, data) => { if (IsWindowVisible(window) && Type(window) == "#32770") dialogs.Add(window); return true; }, IntPtr.Zero);
          if (DateTime.UtcNow > until) {
            foreach (var dialog in dialogs) { int owner; GetWindowThreadProcessId(dialog, out owner); try { System.Diagnostics.Process.GetProcessById(owner).Kill(); } catch (ArgumentException) { } }
            throw new TimeoutException("the installer did not end within " + seconds + " s");
          }
          foreach (var dialog in dialogs) {
            IntPtr page = FindWindowEx(dialog, IntPtr.Zero, "#32770", null), next = GetDlgItem(dialog, 1);
            // a page that still works has its button off
            if (page != IntPtr.Zero && !(IsWindowVisible(page) && IsWindowVisible(next) && IsWindowEnabled(next))) continue;
            if (!passed.Add(page == IntPtr.Zero ? dialog : page)) continue;
            Thread.Sleep(300); // it is drawn
            Pass(dialog, page, first);
          }
        }
        GetExitCodeProcess(process.process, out code);
        CloseHandle(process.process);
        CloseHandle(process.thread);
      } catch (Exception error) { failed = error; }
    });
    thread.Start();
    thread.Join();
    CloseDesktop(desktop);
    if (failed != null) throw failed;
    return code;
  }
}
'@
exit [ClickThrough]::Run($Program, $Arguments, $Choose -eq 'first', $Seconds)
