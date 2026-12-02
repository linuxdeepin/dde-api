// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
// SPDX-License-Identifier: GPL-3.0-or-later

#include <assert.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#include <wayland-server.h>

#include "probe-server.h"

static void destroy(struct wl_client *client, struct wl_resource *resource)
{
    (void)client;
    wl_resource_destroy(resource);
}

static void receive_fd(int fd)
{
    char buf[8];
    assert(read(fd, buf, sizeof(buf)) == 7 && memcmp(buf, "from-go", 7) == 0);
    close(fd);
}

static int reply_fd(void)
{
    int fds[2];
    assert(pipe(fds) == 0);
    assert(write(fds[1], "from-c", 6) == 6);
    close(fds[1]);
    return fds[0];
}

static void child_exchange_fd(struct wl_client *client, struct wl_resource *resource, int32_t fd)
{
    (void)client;
    receive_fd(fd);
    fd = reply_fd();
    dde_go_probe_child_send_child_file(resource, fd);
    close(fd);
}

static const struct dde_go_probe_child_interface child_impl = {
    .destroy = destroy,
    .exchange_fd = child_exchange_fd,
};

static struct wl_resource *make_child(struct wl_client *client, uint32_t id)
{
    struct wl_resource *child = wl_resource_create(client, &dde_go_probe_child_interface, 1, id);
    assert(child);
    wl_resource_set_implementation(child, &child_impl, NULL, NULL);
    return child;
}

static void create_child(struct wl_client *client, struct wl_resource *resource, uint32_t id)
{
    (void)resource;
    make_child(client, id);
}

static void send_values(struct wl_client *client, struct wl_resource *resource, int32_t signed_value,
                        uint32_t flags, wl_fixed_t fraction, const char *text, const char *optional,
                        struct wl_array *data, struct wl_resource *child,
                        struct wl_resource *maybe_child, int32_t fd)
{
    const char pattern[] = {0, 7, -1};
    assert(signed_value == -123 && flags == 0x80000001 && fraction == -320);
    assert(strcmp(text, "布局!") == 0);
    assert(data->size == sizeof(pattern) && memcmp(data->data, pattern, data->size) == 0);
    assert(child && wl_resource_instance_of(child, &dde_go_probe_child_interface, &child_impl));
    assert(optional ? *optional == '\0' && maybe_child == child : !maybe_child);
    receive_fd(fd);
    fd = reply_fd();
    dde_go_probe_send_values(resource, -456, flags, 384, "应答!", optional, data, child, maybe_child, fd);
    close(fd);
    if (!optional) {
        struct wl_resource *server_child = make_child(client, 0);
        dde_go_probe_send_child_created(resource, server_child);
        fd = reply_fd();
        dde_go_probe_child_send_child_file(server_child, fd);
        close(fd);
    }
}

static const struct dde_go_probe_interface probe_impl = {
    .destroy = destroy,
    .make_child = create_child,
    .send_values = send_values,
};

static void bind_probe(struct wl_client *client, void *data, uint32_t version, uint32_t id)
{
    (void)data;
    struct wl_resource *resource = wl_resource_create(client, &dde_go_probe_interface, version, id);
    assert(resource);
    wl_resource_set_implementation(resource, &probe_impl, NULL, NULL);
}

static void get_pointer(struct wl_client *client, struct wl_resource *seat, uint32_t id)
{
    assert(wl_resource_create(client, &wl_pointer_interface, wl_resource_get_version(seat), id));
}

static void get_keyboard(struct wl_client *client, struct wl_resource *seat, uint32_t id)
{
    struct wl_resource *keyboard = wl_resource_create(client, &wl_keyboard_interface, wl_resource_get_version(seat), id);
    assert(keyboard);
    wl_keyboard_send_repeat_info(keyboard, 25, 300);
}

static void get_touch(struct wl_client *client, struct wl_resource *seat, uint32_t id)
{
    assert(wl_resource_create(client, &wl_touch_interface, wl_resource_get_version(seat), id));
}

static const struct wl_seat_interface seat_impl = {
    .get_pointer = get_pointer,
    .get_keyboard = get_keyboard,
    .get_touch = get_touch,
    .release = destroy,
};

static void bind_seat(struct wl_client *client, void *data, uint32_t version, uint32_t id)
{
    (void)data;
    struct wl_resource *seat = wl_resource_create(client, &wl_seat_interface, version, id);
    assert(seat);
    wl_resource_set_implementation(seat, &seat_impl, NULL, NULL);
    wl_seat_send_capabilities(seat, WL_SEAT_CAPABILITY_POINTER | WL_SEAT_CAPABILITY_KEYBOARD | WL_SEAT_CAPABILITY_TOUCH);
}

int main(int argc, char **argv)
{
    assert(argc == 2);
    struct wl_display *display = wl_display_create();
    assert(display);
    assert(wl_global_create(display, &dde_go_probe_interface, 2, NULL, bind_probe));
    assert(wl_global_create(display, &wl_seat_interface, 5, NULL, bind_seat));
    assert(wl_display_add_socket(display, argv[1]) == 0);
    puts("ready");
    fflush(stdout);
    wl_display_run(display);
    wl_display_destroy(display);
    return 0;
}
