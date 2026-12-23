// Plays the person at the PC. Windows only lets a program click on a window of the system if it runs as
// the system too, on the person's screen, hence the detour. All of it is started as SYSTEM, from a scheduled task.
//   person.exe go C:\\person.txt     moves the real pointer and clicks with it: a line like m 400 30;d;m 380 60;u
//   person.exe shell USER PASSWORD   signs USER in the way Windows does at the sign-in screen and starts the desktop
//                                    with that sign-in: an administrator then has to be asked before anything runs as one
//                                    (the test machine's own desktop runs as administrator, so it never asks)
#include <windows.h>
#include <wtsapi32.h>
#include <userenv.h>
#include <aclapi.h>
#include <tlhelp32.h>
#include <stdio.h>
#include <string.h>
static void allow(HANDLE h, PSID who, DWORD mask) { // lets that sign-in draw on the screen
    PACL old = nullptr, acl = nullptr; PSECURITY_DESCRIPTOR sd = nullptr; EXPLICIT_ACCESSA e{};
    GetSecurityInfo(h, SE_WINDOW_OBJECT, DACL_SECURITY_INFORMATION, nullptr, nullptr, &old, nullptr, &sd);
    e.grfAccessPermissions = mask; e.grfAccessMode = GRANT_ACCESS; e.grfInheritance = NO_INHERITANCE; e.Trustee.TrusteeForm = TRUSTEE_IS_SID; e.Trustee.ptstrName = (LPSTR)who;
    DWORD a = SetEntriesInAclA(1, &e, old, &acl), b = SetSecurityInfo(h, SE_WINDOW_OBJECT, DACL_SECURITY_INFORMATION, nullptr, nullptr, acl, nullptr);
    printf("allow %lu %lu\n", a, b);
}
static int run(HANDLE d, char* cmd, DWORD wait, DWORD flags, void* env) {
    STARTUPINFOA si{}; si.cb = sizeof si; si.lpDesktop = (LPSTR)"winsta0\\default"; PROCESS_INFORMATION pi;
    if (!CreateProcessAsUserA(d, nullptr, cmd, nullptr, nullptr, FALSE, flags, env, nullptr, &si, &pi)) { printf("start failed %lu\n", GetLastError()); return 3; }
    WaitForSingleObject(pi.hProcess, wait); DWORD c = 0; GetExitCodeProcess(pi.hProcess, &c); printf("%s: %lu exit 0x%lx\n", cmd, pi.dwProcessId, c); return 0;
}
enum { SAY, END, END_ADMIN };
static int desktops(int what) { // counts the running desktops, says which kind they are, or ends them
    int n = 0; PROCESSENTRY32 e{}; e.dwSize = sizeof e; HANDLE all = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
    for (BOOL more = Process32First(all, &e); more; more = Process32Next(all, &e)) {
        if (_stricmp(e.szExeFile, "explorer.exe")) continue;
        n++; HANDLE p = OpenProcess(PROCESS_ALL_ACCESS, FALSE, e.th32ProcessID), t; DWORD up = 9, got;
        if (OpenProcessToken(p, TOKEN_QUERY, &t)) { GetTokenInformation(t, TokenElevation, &up, sizeof up, &got); CloseHandle(t); }
        if (what == END || (what == END_ADMIN && up)) TerminateProcess(p, 1); else if (what == SAY) printf("desktop %lu administrator %lu\n", e.th32ProcessID, up);
        CloseHandle(p);
    }
    CloseHandle(all); return n;
}
static int asSystemOnScreen(const char* args) {
    HANDLE t, d; DWORD s = WTSGetActiveConsoleSessionId(); OpenProcessToken(GetCurrentProcess(), TOKEN_ALL_ACCESS, &t);
    if (!DuplicateTokenEx(t, MAXIMUM_ALLOWED, nullptr, SecurityImpersonation, TokenPrimary, &d) || !SetTokenInformation(d, TokenSessionId, &s, sizeof s)) return 2;
    char me[MAX_PATH], cmd[4000]; GetModuleFileNameA(nullptr, me, MAX_PATH); snprintf(cmd, sizeof cmd, "\"%s\" %s", me, args);
    return run(d, cmd, 60000, CREATE_NO_WINDOW, nullptr);
}
int main(int n, char** a) {
    if (n < 3) return 1;
    char args[1000];
    if (!strcmp(a[1], "go")) { snprintf(args, sizeof args, "do \"%s\"", a[2]); return asSystemOnScreen(args); }
    if (!strcmp(a[1], "shell")) { snprintf(args, sizeof args, "shell2 %s %s", a[2], a[3]); return asSystemOnScreen(args); }
    if (!strcmp(a[1], "shell2")) {
        freopen("C:\\person.log", "w", stdout); setvbuf(stdout, nullptr, _IONBF, 0);
        HANDLE t; if (!LogonUserA(a[2], ".", a[3], LOGON32_LOGON_INTERACTIVE, LOGON32_PROVIDER_DEFAULT, &t)) { printf("sign-in failed %lu\n", GetLastError()); return 5; }
        DWORD k = 0, got = 0, s = WTSGetActiveConsoleSessionId(); GetTokenInformation(t, TokenElevationType, &k, sizeof k, &got);
        printf("kind of sign-in: %lu (3 = has to ask first)\n", k); if (k != TokenElevationTypeLimited) return 6;
        TOKEN_LINKED_TOKEN full{}; if (GetTokenInformation(t, TokenLinkedToken, &full, sizeof full, &got)) printf("session of the full one %d\n", SetTokenInformation(full.LinkedToken, TokenSessionId, &s, sizeof s));
        printf("session %d\n", SetTokenInformation(t, TokenSessionId, &s, sizeof s));
        BYTE u[256]; GetTokenInformation(t, TokenUser, u, sizeof u, &got); PSID sid = ((TOKEN_USER*)u)->User.Sid;
        allow(GetProcessWindowStation(), sid, WINSTA_ALL_ACCESS | READ_CONTROL); allow(GetThreadDesktop(GetCurrentThreadId()), sid, 0x1ff | READ_CONTROL);
        void* env = nullptr; CreateEnvironmentBlock(&env, t, FALSE); char cmd[] = "C:\\Windows\\explorer.exe";
        // Windows brings its own back at once, so for a moment it can't be started at all
        const char *key = "SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\Image File Execution Options\\explorer.exe", none[] = "C:\\Windows\\System32\\rundll32.exe";
        RegSetKeyValueA(HKEY_LOCAL_MACHINE, key, "Debugger", REG_SZ, none, sizeof none);
        for (int quiet = 0, i = 0; quiet < 8 && i < 60; i++, Sleep(500)) quiet = desktops(END) ? 0 : quiet + 1;
        RegDeleteTreeA(HKEY_LOCAL_MACHINE, key);
        char who[] = "C:\\Windows\\System32\\cmd.exe /c whoami /groups > %TEMP%\\w.txt & copy %TEMP%\\w.txt C:\\Users\\Public\\person.who.txt"; run(t, who, 5000, CREATE_UNICODE_ENVIRONMENT, env);
        int r = run(t, cmd, 5000, CREATE_UNICODE_ENVIRONMENT, env); desktops(END_ADMIN); Sleep(3000); desktops(SAY); return r;
    }
    SetProcessDPIAware();
    char buf[4000]{}; FILE* f = fopen(a[2], "r"); if (!f) return 4; fread(buf, 1, sizeof buf - 1, f); fclose(f);
    for (char* p = strtok(buf, ";"); p; p = strtok(nullptr, ";")) {
        int x = 0, y = 0; char c = 0; sscanf(p, " %c %d %d", &c, &x, &y);
        if (c == 'm') { SetCursorPos(x, y); mouse_event(MOUSEEVENTF_MOVE, 0, 0, 0, 0); }
        if (c == 'd') mouse_event(MOUSEEVENTF_LEFTDOWN, 0, 0, 0, 0);
        if (c == 'u') mouse_event(MOUSEEVENTF_LEFTUP, 0, 0, 0, 0);
        if (c == 'w') Sleep(x);
        Sleep(40);
    }
}
