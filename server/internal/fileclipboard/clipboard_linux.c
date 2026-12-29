//go:build linux && !android && cgo

#include <errno.h>
#include <poll.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <xcb/xcb.h>

extern char *xdeskXClipResolve(int gnome);

enum {
    property_chunk = 48 * 1024,
    selection_limit = 4 * 1024 * 1024,
    outgoing_limit = 4,
    selection_timeout = 5000
};

static xcb_connection_t *board;
static xcb_window_t root, owner_window;
static xcb_visualid_t visual;
static xcb_atom_t clipboard, targets, file_urls, gnome_copy, result, own_marker, incr;

struct outgoing_selection {
    xcb_window_t requestor;
    xcb_atom_t property, target;
    char *body;
    size_t size, offset;
    int64_t expires;
};

static struct outgoing_selection outgoing[outgoing_limit];

static int64_t now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static int connected(void) {
    return board && !xcb_connection_has_error(board);
}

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

static xcb_window_t new_window(uint32_t events) {
    xcb_window_t window = xcb_generate_id(board);
    xcb_generic_error_t *error = xcb_request_check(board, xcb_create_window_checked(
        board, XCB_COPY_FROM_PARENT, window, root, 0, 0, 1, 1, 0,
        XCB_WINDOW_CLASS_INPUT_OUTPUT, visual, XCB_CW_EVENT_MASK, &events));
    if (!error) return window;
    free(error);
    return XCB_WINDOW_NONE;
}

static void disconnect(void) {
    for (int i = 0; i < outgoing_limit; i++) {
        free(outgoing[i].body);
        outgoing[i] = (struct outgoing_selection){0};
    }
    if (board) xcb_disconnect(board);
    board = NULL;
}

int xdesk_file_clip_init(void) {
    if (connected()) return 1;
    disconnect();
    int screen = 0;
    board = xcb_connect(NULL, &screen);
    if (!connected()) goto fail;
    xcb_screen_iterator_t screens = xcb_setup_roots_iterator(xcb_get_setup(board));
    for (; screen > 0 && screens.rem; screen--) xcb_screen_next(&screens);
    if (!screens.rem) goto fail;
    root = screens.data->root;
    visual = screens.data->root_visual;
    owner_window = new_window(0);
    clipboard = atom("CLIPBOARD");
    targets = atom("TARGETS");
    file_urls = atom("text/uri-list");
    gnome_copy = atom("x-special/gnome-copied-files");
    result = atom("_XDESK_FILE_CLIPBOARD_RESULT");
    own_marker = atom("application/x-xdesk-file-offer");
    incr = atom("INCR");
    if (owner_window && clipboard && targets && file_urls && gnome_copy && result && own_marker && incr) return 1;

fail:
    disconnect();
    return 0;
}

void xdesk_file_clip_claim(void) {
    if (!connected()) return;
    xcb_set_selection_owner(board, owner_window, clipboard, XCB_CURRENT_TIME);
    xcb_flush(board);
}

static void discard_outgoing(struct outgoing_selection *transfer, int window_destroyed) {
    xcb_window_t requestor = transfer->requestor;
    free(transfer->body);
    *transfer = (struct outgoing_selection){0};
    if (window_destroyed) return;
    for (int i = 0; i < outgoing_limit; i++)
        if (outgoing[i].requestor == requestor) return;
    uint32_t events = 0;
    xcb_change_window_attributes(board, requestor, XCB_CW_EVENT_MASK, &events);
}

static int start_outgoing(const xcb_selection_request_event_t *req, xcb_atom_t property,
                          char *body, size_t size) {
    struct outgoing_selection *slot = NULL;
    for (int i = 0; i < outgoing_limit; i++) {
        struct outgoing_selection *transfer = &outgoing[i];
        if (transfer->requestor == req->requestor && transfer->property == property) return 0;
        if (!transfer->requestor && !slot) slot = transfer;
    }
    if (!slot) return 0;

    uint32_t events = XCB_EVENT_MASK_PROPERTY_CHANGE | XCB_EVENT_MASK_STRUCTURE_NOTIFY;
    xcb_generic_error_t *error = xcb_request_check(board, xcb_change_window_attributes_checked(
        board, req->requestor, XCB_CW_EVENT_MASK, &events));
    if (error) {
        free(error);
        return 0;
    }
    *slot = (struct outgoing_selection){
        .requestor = req->requestor, .property = property, .target = req->target,
        .body = body, .size = size, .expires = now_ms() + selection_timeout
    };
    uint32_t length = (uint32_t)size;
    xcb_change_property(board, XCB_PROP_MODE_REPLACE, req->requestor, property, incr, 32, 1, &length);
    return 1;
}

static void send_chunk(const xcb_property_notify_event_t *event) {
    if (event->state != XCB_PROPERTY_DELETE) return;
    for (int i = 0; i < outgoing_limit; i++) {
        struct outgoing_selection *transfer = &outgoing[i];
        if (transfer->requestor != event->window || transfer->property != event->atom) continue;
        size_t remaining = transfer->size - transfer->offset;
        size_t size = remaining < property_chunk ? remaining : property_chunk;
        xcb_change_property(board, XCB_PROP_MODE_REPLACE, transfer->requestor, transfer->property,
            transfer->target, 8, (uint32_t)size, transfer->body + transfer->offset);
        transfer->offset += size;
        transfer->expires = now_ms() + selection_timeout;
        if (!size) discard_outgoing(transfer, 0);
        xcb_flush(board);
        return;
    }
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
        size_t length = body ? strlen(body) : 0;
        if (length && length <= selection_limit && get_owner() == owner_window) {
            if (length <= property_chunk) {
                xcb_change_property(board, XCB_PROP_MODE_REPLACE, req->requestor, prop, req->target, 8, (uint32_t)length, body);
                reply.property = prop;
            } else if (start_outgoing(req, prop, body, length)) {
                reply.property = prop;
                body = NULL; // the requestor now drives the transfer
            }
        }
        free(body);
    }
    memcpy(packet, &reply, sizeof(reply));
    xcb_send_event(board, 0, req->requestor, XCB_EVENT_MASK_NO_EVENT, packet);
    xcb_flush(board);
}

static void service_event(xcb_generic_event_t *event, int allow) {
    switch (event->response_type & 127) {
    case XCB_SELECTION_REQUEST:
        respond((xcb_selection_request_event_t *)event, allow);
        break;
    case XCB_PROPERTY_NOTIFY:
        send_chunk((xcb_property_notify_event_t *)event);
        break;
    case XCB_DESTROY_NOTIFY: {
        xcb_window_t window = ((xcb_destroy_notify_event_t *)event)->window;
        for (int i = 0; i < outgoing_limit; i++)
            if (outgoing[i].requestor == window) discard_outgoing(&outgoing[i], 1);
        break;
    }
    }
}

static xcb_get_property_reply_t *read_property(xcb_window_t requestor, size_t maximum) {
    return xcb_get_property_reply(board, xcb_get_property(
        board, 1, requestor, result, XCB_GET_PROPERTY_TYPE_ANY, 0, (uint32_t)(maximum / 4)), NULL);
}

static char *selection_property(xcb_atom_t target, xcb_atom_t want, int bits, size_t *length, int *available) {
    *length = 0;
    *available = 0;
    // A different window on each read isolates late replies to timed-out requests.
    xcb_window_t requestor = new_window(XCB_EVENT_MASK_PROPERTY_CHANGE);
    if (requestor == XCB_WINDOW_NONE) return NULL;
    xcb_convert_selection(board, requestor, clipboard, target, result, XCB_CURRENT_TIME);
    xcb_flush(board);
    int64_t deadline = now_ms() + selection_timeout;
    int64_t idle = now_ms() + 750;
    char *data = NULL;
    int done = 0, streaming = 0;
    while (connected() && !done) {
        int64_t remaining = (deadline < idle ? deadline : idle) - now_ms();
        if (remaining <= 0) break;
        xcb_generic_event_t *event = xcb_poll_for_event(board);
        if (!event) {
            struct pollfd fd = {xcb_get_file_descriptor(board), POLLIN, 0};
            if (poll(&fd, 1, (int)remaining) < 0 && errno != EINTR) break;
            continue;
        }
        uint8_t kind = event->response_type & 127;
        int read = 0;
        if (!streaming && kind == XCB_SELECTION_NOTIFY) {
            const xcb_selection_notify_event_t *notify = (xcb_selection_notify_event_t *)event;
            if (notify->requestor == requestor && notify->target == target && notify->selection == clipboard) {
                if (notify->property == result) read = 1;
                else if (notify->property == XCB_ATOM_NONE) {
                    *available = 1;
                    free(event);
                    break;
                }
            }
        } else if (streaming && kind == XCB_PROPERTY_NOTIFY) {
            const xcb_property_notify_event_t *property = (xcb_property_notify_event_t *)event;
            read = property->window == requestor && property->atom == result && property->state == XCB_PROPERTY_NEW_VALUE;
        }
        service_event(event, 0);
        free(event);
        if (!read) continue;

        xcb_get_property_reply_t *value = read_property(requestor, streaming ? selection_limit - *length : selection_limit);
        if (!value) break;
        size_t size = (size_t)xcb_get_property_value_length(value);
        if (value->bytes_after) {
            free(value);
            break;
        }
        if (!streaming && value->type == incr && value->format == 32 && size == sizeof(uint32_t)) {
            uint32_t estimate;
            memcpy(&estimate, xcb_get_property_value(value), sizeof(estimate));
            free(value);
            if (estimate > selection_limit) break;
            streaming = 1;
            idle = now_ms() + 1000;
            continue;
        }
        if (value->type != want || value->format != bits || size > selection_limit - *length) {
            free(value);
            break;
        }
        char *next = realloc(data, *length + size + 1);
        if (!next) {
            free(value);
            break;
        }
        data = next;
        memcpy(data + *length, xcb_get_property_value(value), size);
        *length += size;
        data[*length] = '\0';
        free(value);
        idle = now_ms() + 1000;
        done = !streaming || !size;
    }
    xcb_destroy_window(board, requestor);
    xcb_flush(board);
    if (done) {
        *available = 1;
        return data;
    }
    free(data);
    return NULL;
}

char *xdesk_file_clip_read(void) {
    if (!connected()) return NULL;
    xcb_window_t owner = get_owner();
    if (!connected()) return NULL;
    if (owner == XCB_WINDOW_NONE || owner == owner_window) return strdup("");
    int available = 0;
    size_t length = 0;
    char *data = selection_property(targets, XCB_ATOM_ATOM, 32, &length, &available);
    if (!data) return available ? strdup("") : NULL;
    xcb_atom_t kind = XCB_ATOM_NONE;
    const xcb_atom_t *atoms = (const xcb_atom_t *)data;
    for (size_t i = 0; i < length / sizeof(xcb_atom_t); i++) {
        if (atoms[i] == own_marker) {
            free(data);
            return strdup("");
        }
        if (atoms[i] == file_urls || (atoms[i] == gnome_copy && kind == XCB_ATOM_NONE)) kind = atoms[i];
    }
    free(data);
    if (kind == XCB_ATOM_NONE || get_owner() != owner) return strdup("");
    data = selection_property(kind, kind, 8, &length, &available);
    if (data && (memchr(data, 0, length) || get_owner() != owner)) {
        free(data);
        return NULL;
    }
    return data ? data : (available ? strdup("") : NULL);
}

int xdesk_file_clip_service(void) {
    if (!connected()) return 0;
    xcb_generic_event_t *event;
    while ((event = xcb_poll_for_event(board)) != NULL) {
        service_event(event, 1);
        free(event);
    }
    int64_t now = now_ms();
    for (int i = 0; i < outgoing_limit; i++)
        if (outgoing[i].requestor && outgoing[i].expires <= now) discard_outgoing(&outgoing[i], 0);
    xcb_flush(board);
    return connected();
}
