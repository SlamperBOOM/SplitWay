// Exercise the WiX 5 callback with a fake desktop. Never activate real windows.
#include <windows.h>
#undef NDEBUG
#include <assert.h>

static HWND window = (HWND)1;
static HWND foreground;
static BOOL visible, minimized, allowed;
static int attempts, flashes;

static BOOL activate(HWND target) {
    assert(target == window);
    ++attempts;
    return allowed;
}

static BOOL fakeFlash(FLASHWINFO *info) {
    assert(info->hwnd == window && info->uCount == 1 && info->dwFlags == FLASHW_TRAY);
    ++flashes;
    return TRUE;
}

#define GetForegroundWindow() foreground
#define IsWindowVisible(h) ((h) == window && visible)
#define IsIconic(h) minimized
#define SetForegroundWindow activate
#define FlashWindowEx fakeFlash
#include "focus.c"

int main(void) {
    Command command = { sizeof(command), 6, 4 };
    CreateArgs args = { sizeof(args), 0, NULL, &command };
    CreateResults result = { sizeof(result), NULL, NULL };
    ThemeLoaded theme = { sizeof(theme), window };
    ElevateComplete done = { 5, S_OK };
    assert(BAFunctionsCreate(&args, &result) == S_OK && result.proc);
    #define send(id, data) result.proc(id, data, NULL, result.context)
    assert(send(1025, NULL) == E_NOTIMPL);

    // Keep WixStdBA's ID and all flags except EXCLUDE_VISIBLE for Repair.
    ControlLoading loading = { sizeof(loading), L"UninstallButton" };
    ControlResults flags = { sizeof(flags), FALSE, 0x8004, 0x0f };
    assert(result.proc(1026, &loading, &flags, result.context) == E_NOTIMPL);
    assert(!flags.processed && flags.automaticBehavior == 0x0f);
    loading.name = NULL;
    assert(result.proc(1026, &loading, &flags, result.context) == E_NOTIMPL);
    loading.name = L"RepairButton";
    flags.size--;
    assert(result.proc(1026, &loading, &flags, result.context) == E_NOTIMPL);
    assert(!flags.processed && flags.automaticBehavior == 0x0f);
    flags.size++;
    assert(result.proc(1026, &loading, &flags, result.context) == S_OK);
    assert(flags.id == 0x8004 && flags.processed && flags.automaticBehavior == 0x0d);

    send(1024, &theme);
    visible = allowed = TRUE;
    send(65561, NULL); // already in background
    send(65562, &done);
    assert(!attempts);
    foreground = window;
    send(65561, NULL);
    foreground = (HWND)2; // another window is in front after UAC
    send(65562, &done);
    send(65562, &done);
    assert(attempts == 1 && !flashes);

    foreground = window;
    send(65561, NULL);
    send(65562, &done); // already back
    send(65561, NULL);
    foreground = NULL;
    done.status = E_ABORT;
    send(65562, &done);
    done.status = S_OK;
    foreground = window;
    send(65561, NULL);
    minimized = TRUE;
    foreground = NULL;
    send(65562, &done);
    assert(attempts == 1 && !flashes);

    minimized = FALSE;
    foreground = window;
    send(65561, NULL);
    foreground = NULL;
    allowed = FALSE;
    send(65562, &done);
    assert(attempts == 2 && flashes == 1);

    for (command.display = 1; command.display <= 3; ++command.display) {
        assert(BAFunctionsCreate(&args, &result) == S_OK);
        flags.processed = FALSE;
        flags.automaticBehavior = 0x0f;
        assert(result.proc(1026, &loading, &flags, result.context) == E_NOTIMPL);
        assert(!flags.processed && flags.automaticBehavior == 0x0f);
        foreground = window;
        send(1024, &theme);
        send(65561, NULL);
        foreground = NULL;
        send(65562, &done);
    }
    assert(attempts == 2 && flashes == 1);
    return 0;
}
