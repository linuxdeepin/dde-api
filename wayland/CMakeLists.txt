# SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
#
# SPDX-License-Identifier: GPL-3.0-or-later

cmake_minimum_required(VERSION 3.17)
project(DDEGoWayland LANGUAGES NONE)

find_program(GO_EXECUTABLE go REQUIRED)
set(WAYLAND_CORE_XML "/usr/share/wayland/wayland.xml" CACHE FILEPATH "Wayland core protocol XML")
set(WAYLAND_PROTOCOL_XML "" CACHE FILEPATH "Optional extension protocol XML")
set(WAYLAND_PROTOCOL_PACKAGE inputmanager CACHE STRING "Go package for the extension bindings")

function(dde_generate_wayland_client output package xml)
    get_filename_component(output_dir "${output}" DIRECTORY)
    set(scanner "${CMAKE_CURRENT_SOURCE_DIR}/../cmd/go-wayland-scanner/main.go")
    file(GENERATE OUTPUT "${output}.settings" CONTENT "${package}\n${xml}\n${ARGN}\n")
    add_custom_command(OUTPUT "${output}"
        COMMAND "${CMAKE_COMMAND}" -E make_directory "${output_dir}"
        COMMAND "${CMAKE_COMMAND}" -E env --unset=GOOS --unset=GOARCH --unset=GOFLAGS
            GOENV=off GO111MODULE=off CGO_ENABLED=0 "${GO_EXECUTABLE}" run "${scanner}"
            -package "${package}" -o "${output}" ${ARGN} "${xml}"
        DEPENDS "${scanner}" "${xml}" "${output}.settings"
        VERBATIM)
endfunction()

set(core "${CMAKE_CURRENT_BINARY_DIR}/core/wayland-client-protocol.go")
dde_generate_wayland_client("${core}" core "${WAYLAND_CORE_XML}"
    -interfaces wl_display,wl_registry,wl_callback,wl_seat,wl_pointer,wl_keyboard,wl_touch)
set(bindings "${core}")
if(WAYLAND_PROTOCOL_XML)
    get_filename_component(protocol_name "${WAYLAND_PROTOCOL_XML}" NAME_WE)
    set(extension "${CMAKE_CURRENT_BINARY_DIR}/${WAYLAND_PROTOCOL_PACKAGE}/wayland-${protocol_name}-client-protocol.go")
    dde_generate_wayland_client("${extension}" "${WAYLAND_PROTOCOL_PACKAGE}" "${WAYLAND_PROTOCOL_XML}")
    list(APPEND bindings "${extension}")
endif()
add_custom_target(wayland-client-bindings ALL DEPENDS ${bindings})

enable_testing()
add_test(NAME wayland-client-interop COMMAND sh "${CMAKE_CURRENT_SOURCE_DIR}/testdata/interop/run.sh")
set_tests_properties(wayland-client-interop PROPERTIES TIMEOUT 60)
