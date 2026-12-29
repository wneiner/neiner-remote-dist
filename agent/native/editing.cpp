// Is there a place to type where somebody just clicked? Asked of UI Automation, the way Windows' own touch keyboard does.
#include <windows.h>
#include <initguid.h>
#include <uiautomation.h>
#include <atomic>
#include <cwchar>
#include "capture.h"
#ifndef UIA_TextEditPatternId
#define UIA_TextEditPatternId 10032
#endif
#ifndef UIA_IsReadOnlyAttributeId
#define UIA_IsReadOnlyAttributeId 40015
#endif

namespace {
struct EditAsk { HDESK desk; std::atomic<int> refs{2}; int answer = -1; };
void drop(EditAsk* a) { if (--a->refs == 0) delete a; }

template <class T> struct Ref { T* p = nullptr; ~Ref() { if (p) p->Release(); } T* operator->() { return p; } T** operator&() { return &p; } explicit operator bool() const { return p; } };

bool ibeam() {
    CURSORINFO c = {sizeof c};
    return GetCursorInfo(&c) && c.hCursor && c.hCursor == LoadCursor(nullptr, IDC_IBEAM);
}

// 1: text can be typed into it, 0: it can't, -1: it doesn't say
int writable(IUIAutomationElement* e) {
    CONTROLTYPEID type = 0; BSTR cls = nullptr; BOOL on = TRUE;
    e->get_CurrentControlType(&type); e->get_CurrentIsEnabled(&on);
    if (!on) return 0;
    if (SUCCEEDED(e->get_CurrentClassName(&cls)) && cls) {
        bool term = !wcscmp(cls, L"TermControl") || !wcscmp(cls, L"ConsoleWindowClass") || !wcscmp(cls, L"mintty");
        SysFreeString(cls);
        if (term) return 1;
    }
    Ref<IUIAutomationValuePattern> v; Ref<IUIAutomationTextPattern> t;
    e->GetCurrentPatternAs(UIA_ValuePatternId, IID_IUIAutomationValuePattern, (void**)&v);
    e->GetCurrentPatternAs(UIA_TextPatternId, IID_IUIAutomationTextPattern, (void**)&t);
    BOOL ro = TRUE; bool said = v && SUCCEEDED(v->get_CurrentIsReadOnly(&ro));
    if (type == UIA_EditControlTypeId) return said ? !ro : 1;
    if (type == UIA_DocumentControlTypeId || type == UIA_TextControlTypeId) {
        if (said) return !ro;
        Ref<IUIAutomationTextRange> r; VARIANT x; VariantInit(&x); int a = -1;
        if (t && SUCCEEDED(t->get_DocumentRange(&r)) && r && SUCCEEDED(r->GetAttributeValue(UIA_IsReadOnlyAttributeId, &x)) && x.vt == VT_BOOL) a = x.boolVal ? 0 : 1;
        VariantClear(&x);
        return a;
    }
    if (type == UIA_ComboBoxControlTypeId || type == UIA_SpinnerControlTypeId) return t && said ? !ro : -1;
    if (type == UIA_CustomControlTypeId || type == UIA_PaneControlTypeId || type == UIA_GroupControlTypeId) {
        Ref<IUnknown> te; e->GetCurrentPattern(UIA_TextEditPatternId, &te); // a rich text field of a web page is a group that can be edited
        return te ? 1 : t ? (said ? !ro : ibeam()) : -1;
    }
    return 0;
}

DWORD WINAPI edit_thread(void* p) {
    EditAsk* a = (EditAsk*)p;
    if (a->desk) SetThreadDesktop(a->desk);
    CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    {
        Ref<IUIAutomation> ui;
        int r = -1; POINT pt = {}; GetCursorPos(&pt);
        if (SUCCEEDED(CoCreateInstance(CLSID_CUIAutomation, nullptr, CLSCTX_INPROC_SERVER, IID_IUIAutomation, (void**)&ui)) && ui) {
            Ref<IUIAutomationElement> f;
            if (SUCCEEDED(ui->GetFocusedElement(&f)) && f) {
                r = writable(f.p);
                RECT q;
                if (r == 1 && SUCCEEDED(f->get_CurrentBoundingRectangle(&q))) { // still in the box from before, but clicked elsewhere
                    InflateRect(&q, 14, 14);
                    if (!PtInRect(&q, pt) && !ibeam()) r = 0;
                }
            }
        }
        if (r == -1) { // old programs: a blinking caret of Windows' own
            GUITHREADINFO g = {sizeof g};
            if (GetGUIThreadInfo(0, &g)) r = g.hwndCaret && ibeam() ? 1 : 0;
        }
        a->answer = r;
    }
    CoUninitialize();
    drop(a);
    return 0;
}
}

extern "C" int nr_editing(void* desk) {
    EditAsk* a = new EditAsk; a->desk = (HDESK)desk;
    HANDLE t = CreateThread(nullptr, 0, edit_thread, a, 0, nullptr);
    if (!t) { delete a; return -1; }
    // A program that hangs doesn't answer; its thread ends by itself later.
    int r = WaitForSingleObject(t, 900) == WAIT_OBJECT_0 ? a->answer : -1;
    CloseHandle(t);
    drop(a);
    return r;
}
