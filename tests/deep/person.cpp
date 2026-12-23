// Plays the person at the PC: moves the real pointer and clicks with it. Windows only lets a program
// click on a window of the system if it runs as the system too, on the person's screen, hence the detour.
//   person.exe go C:\\person.txt     (as SYSTEM, for example from a scheduled task), with a line like m 400 30;d;m 380 60;u
#include <windows.h>
#include <wtsapi32.h>
#include <stdio.h>
#include <string.h>
int main(int n, char** a) {
    if (n < 3) return 1;
    if (!strcmp(a[1], "go")) {
        HANDLE t, d; DWORD s = WTSGetActiveConsoleSessionId(); OpenProcessToken(GetCurrentProcess(), TOKEN_ALL_ACCESS, &t);
        if (!DuplicateTokenEx(t, MAXIMUM_ALLOWED, nullptr, SecurityImpersonation, TokenPrimary, &d) || !SetTokenInformation(d, TokenSessionId, &s, sizeof s)) return 2;
        char me[MAX_PATH], cmd[4000]; GetModuleFileNameA(nullptr, me, MAX_PATH); snprintf(cmd, sizeof cmd, "\"%s\" do \"%s\"", me, a[2]);
        STARTUPINFOA si{}; si.cb = sizeof si; si.lpDesktop = (LPSTR)"winsta0\\default"; PROCESS_INFORMATION pi;
        if (!CreateProcessAsUserA(d, nullptr, cmd, nullptr, nullptr, FALSE, CREATE_NO_WINDOW, nullptr, nullptr, &si, &pi)) return 3;
        WaitForSingleObject(pi.hProcess, 20000); return 0;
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
