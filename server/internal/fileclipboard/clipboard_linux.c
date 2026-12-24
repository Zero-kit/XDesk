//go:build linux && !android && cgo

#include <xcb/xcb.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

extern char *xdeskXClipResolve(int gnome);

static xcb_connection_t *board;
static xcb_window_t owner_window;
static xcb_atom_t clipboard, targets, file_urls, gnome_copy, result, own_marker;

static xcb_atom_t atom(const char *name) {
    xcb_intern_atom_reply_t *reply = xcb_intern_atom_reply(
        board, xcb_intern_atom(board, 0, (uint16_t)strlen(name), name), NULL);
    if (!reply) return XCB_ATOM_NONE;
    xcb_atom_t value = reply->atom;
    free(reply);
    return value;
}

static xcb_window_t get_owner(void) {
    xcb_get_selection_owner_reply_t *reply = xcb_get_selection_owner_reply(
        board, xcb_get_selection_owner(board, clipboard), NULL);
    if (!reply) return XCB_WINDOW_NONE;
    xcb_window_t window = reply->owner;
    free(reply);
    return window;
}

int xdesk_file_clip_init(void) {
    int screen = 0;
    board = xcb_connect(NULL, &screen);
    if (!board || xcb_connection_has_error(board)) goto fail;
    xcb_screen_iterator_t screens = xcb_setup_roots_iterator(xcb_get_setup(board));
    for (; screen > 0 && screens.rem; screen--) xcb_screen_next(&screens);
    if (!screens.rem) goto fail;
    owner_window = xcb_generate_id(board);
    xcb_create_window(board, XCB_COPY_FROM_PARENT, owner_window, screens.data->root,
        0, 0, 1, 1, 0, XCB_WINDOW_CLASS_INPUT_OUTPUT, screens.data->root_visual, 0, NULL);
    clipboard = atom("CLIPBOARD");
    targets = atom("TARGETS");
    file_urls = atom("text/uri-list");
    gnome_copy = atom("x-special/gnome-copied-files");
    result = atom("_XDESK_FILE_CLIPBOARD_RESULT");
    own_marker = atom("application/x-xdesk-file-offer");
    if (clipboard && targets && file_urls && gnome_copy && result && own_marker) return 1;

fail:
    if (board) xcb_disconnect(board);
    board = NULL;
    return 0;
}

void xdesk_file_clip_claim(void) {
    xcb_set_selection_owner(board, owner_window, clipboard, XCB_CURRENT_TIME);
    xcb_flush(board);
}

static void respond(const xcb_selection_request_event_t *req, int allow) {
    xcb_atom_t prop = req->property == XCB_ATOM_NONE ? req->target : req->property;
    char packet[32] = {0};
    xcb_selection_notify_event_t reply = {0};
    reply.response_type = XCB_SELECTION_NOTIFY;
    reply.requestor = req->requestor;
    reply.selection = req->selection;
    reply.target = req->target;
    reply.time = req->time;
    if (allow && req->selection == clipboard && req->target == targets) {
        xcb_atom_t supported[] = {targets, file_urls, gnome_copy, own_marker};
        xcb_change_property(board, XCB_PROP_MODE_REPLACE, req->requestor, prop, XCB_ATOM_ATOM, 32, 4, supported);
        reply.property = prop;
    } else if (allow && req->selection == clipboard && (req->target == file_urls || req->target == gnome_copy)) {
        char *body = xdeskXClipResolve(req->target == gnome_copy);
        if (body && strlen(body) <= 192 * 1024 && get_owner() == owner_window) {
            xcb_change_property(board, XCB_PROP_MODE_REPLACE, req->requestor, prop, req->target, 8, (uint32_t)strlen(body), body);
            reply.property = prop;
        }
        free(body);
    }
    memcpy(packet, &reply, sizeof(reply));
    xcb_send_event(board, 0, req->requestor, XCB_EVENT_MASK_NO_EVENT, packet);
    xcb_flush(board);
}

static xcb_get_property_reply_t *selection_property(xcb_atom_t type, xcb_atom_t want, int bits, int *available) {
    *available = 0;
    xcb_delete_property(board, owner_window, result);
    xcb_convert_selection(board, owner_window, clipboard, type, result, XCB_CURRENT_TIME);
    xcb_flush(board);
    for (int i = 0; i < 40; i++) {
        xcb_generic_event_t *event;
        while ((event = xcb_poll_for_event(board)) != NULL) {
            uint8_t kind = event->response_type & 127;
            if (kind == XCB_SELECTION_REQUEST) respond((xcb_selection_request_event_t *)event, 0);
            if (kind == XCB_SELECTION_NOTIFY) {
                xcb_selection_notify_event_t notify = *(xcb_selection_notify_event_t *)event;
                free(event);
                if (notify.requestor != owner_window || notify.target != type || notify.selection != clipboard) continue;
                if (notify.property != result) {
                    *available = 1;
                    return NULL;
                }
                xcb_get_property_reply_t *value = xcb_get_property_reply(board,
                    xcb_get_property(board, 1, owner_window, result, want, 0, (192 * 1024) / 4), NULL);
                if (value && value->type == want && value->format == bits && !value->bytes_after) {
                    *available = 1;
                    return value;
                }
                free(value);
                return NULL;
            }
            free(event);
        }
        struct timespec sleep = {0, 4000000L};
        nanosleep(&sleep, NULL);
    }
    return NULL;
}

char *xdesk_file_clip_read(void) {
    xcb_window_t owner = get_owner();
    if (owner == XCB_WINDOW_NONE || owner == owner_window) return strdup("");
    int available = 0;
    xcb_get_property_reply_t *prop = selection_property(targets, XCB_ATOM_ATOM, 32, &available);
    if (!prop) return available ? strdup("") : NULL;
    xcb_atom_t kind = XCB_ATOM_NONE;
    xcb_atom_t *value = xcb_get_property_value(prop);
    int n = xcb_get_property_value_length(prop) / (int)sizeof(xcb_atom_t);
    for (int i = 0; i < n; i++) {
        xcb_atom_t target = value[i];
        if (target == own_marker) {
            free(prop);
            return strdup("");
        }
        if (target == file_urls || (target == gnome_copy && kind == XCB_ATOM_NONE)) kind = target;
    }
    free(prop);
    if (kind == XCB_ATOM_NONE || get_owner() != owner) return strdup("");
    prop = selection_property(kind, kind, 8, &available);
    if (!prop) return available ? strdup("") : NULL;
    char *copy = strndup(xcb_get_property_value(prop), (size_t)xcb_get_property_value_length(prop));
    free(prop);
    return copy;
}

void xdesk_file_clip_service(void) {
    xcb_generic_event_t *event;
    while ((event = xcb_poll_for_event(board)) != NULL) {
        if ((event->response_type & 127) == XCB_SELECTION_REQUEST) respond((xcb_selection_request_event_t *)event, 1);
        free(event);
    }
}
