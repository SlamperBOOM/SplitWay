// WixStdBA 5.0.2 x64. Only the public ABI fields needed by this callback.
// https://github.com/wixtoolset/wix/blob/v5.0.2/src/ext/Bal/wixstdfn/inc/BAFunctions.h
// https://github.com/wixtoolset/wix/blob/v5.0.2/src/api/burn/inc/BootstrapperApplicationTypes.h
#include <windows.h>
#include <stddef.h>

enum { THEME_LOADED = 1024, CONTROL_LOADING = 1026, ELEVATE_BEGIN = 65561, ELEVATE_COMPLETE = 65562, DISPLAY_FULL = 4 };
typedef struct { DWORD size, action, display; } Command;
typedef struct { DWORD size; DWORD64 version; void *engine; const Command *command; } CreateArgs;
typedef HRESULT (WINAPI *Callback)(DWORD, const void *, void *, void *);
typedef struct { DWORD size; Callback proc; void *context; } CreateResults;
typedef struct { DWORD size; HWND window; } ThemeLoaded;
typedef struct { DWORD version; HRESULT status; } ElevateComplete;
typedef struct { DWORD size; LPCWSTR name; } ControlLoading;
typedef struct { DWORD size; BOOL processed; WORD id; DWORD automaticBehavior; } ControlResults;
// WiX 5.0.2 thmutil.h, THEME_CONTROL_AUTOMATIC_BEHAVIOR_EXCLUDE_VISIBLE.
enum { EXCLUDE_VISIBLE = 0x2 };

_Static_assert(offsetof(CreateArgs, command) == 24 && sizeof(CreateResults) == 24, "WiX x64 ABI");
_Static_assert(offsetof(ThemeLoaded, window) == 8, "WiX x64 HWND");
_Static_assert(offsetof(ControlLoading, name) == 8 && offsetof(ControlResults, automaticBehavior) == 12,
               "WiX x64 theme control ABI");

typedef struct {
    PVOID volatile window; // Published by the UI thread, read by Burn callbacks.
    BOOL wasForeground;
} Focus;

static HRESULT WINAPI onMessage(DWORD message, const void *args, void *results, void *context) {
    Focus *state = context;
    if (!state) return message == THEME_LOADED ? S_OK : E_NOTIMPL;
    if (message == CONTROL_LOADING) {
        const ControlLoading *control = args;
        ControlResults *out = results;
        if (!control || control->size < sizeof(*control) || !control->name || !out ||
            out->size < sizeof(*out) ||
            CompareStringOrdinal(control->name, -1, L"RepairButton", -1, FALSE) != CSTR_EQUAL)
            return E_NOTIMPL;
        // WixStdBA normally ignores VisibleCondition on its own buttons.
        // Leave the control ID, click handler and enabled state to WixStdBA.
        out->automaticBehavior &= ~EXCLUDE_VISIBLE;
        out->processed = TRUE;
        return S_OK;
    }
    if (message == THEME_LOADED) {
        const ThemeLoaded *theme = args;
        if (theme && theme->size >= sizeof(*theme))
            InterlockedExchangePointer(&state->window, theme->window);
        return S_OK;
    }
    if (message != ELEVATE_BEGIN && message != ELEVATE_COMPLETE) return E_NOTIMPL;

    HWND window = InterlockedCompareExchangePointer(&state->window, NULL, NULL);
    if (message == ELEVATE_BEGIN) {
        state->wasForeground = window && window == GetForegroundWindow() &&
                               IsWindowVisible(window) && !IsIconic(window);
    } else {
        const ElevateComplete *done = args;
        BOOL restore = state->wasForeground;
        state->wasForeground = FALSE;
        if (restore && done && SUCCEEDED(done->status) && IsWindowVisible(window) &&
            !IsIconic(window) && GetForegroundWindow() != window) {
            // Respect Windows foreground restrictions. Never pin the window on top.
            if (!SetForegroundWindow(window)) {
                FLASHWINFO flash = { sizeof(flash), window, FLASHW_TRAY, 1, 0 };
                FlashWindowEx(&flash);
            }
        }
    }
    return S_OK;
}

__declspec(dllexport) HRESULT WINAPI BAFunctionsCreate(const CreateArgs *args, CreateResults *results) {
    static Focus focus;
    if (!args || args->size < sizeof(*args) || !results || results->size < sizeof(*results) ||
        !args->command) return E_INVALIDARG;

    focus.window = NULL;
    focus.wasForeground = FALSE;
    results->proc = onMessage;
    results->context = args->command->display == DISPLAY_FULL ? &focus : NULL;
    return S_OK;
}

BOOL WINAPI DllMain(HINSTANCE module, DWORD reason, LPVOID reserved) {
    (void)module;
    (void)reason;
    (void)reserved;
    return TRUE;
}
