cmake_minimum_required(VERSION 3.21)

project(RomyManager
    VERSION 0.2.3
    DESCRIPTION "Native desktop manager for Romy Core"
    LANGUAGES CXX
)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

set(CMAKE_AUTOMOC ON)
set(CMAKE_AUTOUIC ON)
set(CMAKE_AUTORCC ON)

find_package(Qt6 6.4 REQUIRED COMPONENTS Core Gui Network Widgets)

add_executable(romy-manager
    src/main.cpp
    src/main_window.cpp
    src/main_window.h
    src/connections_page.cpp
    src/connections_page.h
    src/assignments_page.cpp
    src/assignments_page.h
    src/catalog_page.cpp
    src/catalog_page.h
    src/home_page.cpp
    src/home_page.h
    src/imports_page.cpp
    src/imports_page.h
    src/memory_page.cpp
    src/memory_page.h
    src/models_jobs_page.cpp
    src/models_jobs_page.h
    src/pipelines_page.cpp
    src/pipelines_page.h
    src/runtime_page.cpp
    src/runtime_page.h
    src/setup_wizard.cpp
    src/setup_wizard.h
    src/installer_wizard.cpp
    src/installer_wizard.h
    src/core_api_client.cpp
    src/core_api_client.h
    resources/romy-manager.qrc
)

target_link_libraries(romy-manager
    PRIVATE Qt6::Core Qt6::Gui Qt6::Network Qt6::Widgets
)

target_compile_definitions(romy-manager PRIVATE ROMY_MANAGER_VERSION="${PROJECT_VERSION}")

include(GNUInstallDirs)
install(TARGETS romy-manager RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
install(FILES resources/romy-manager.desktop
    DESTINATION ${CMAKE_INSTALL_DATADIR}/applications)
install(FILES resources/romy-manager.svg
    DESTINATION ${CMAKE_INSTALL_DATADIR}/icons/hicolor/scalable/apps)

option(ROMY_MANAGER_BUILD_TESTS "Build Romy Manager unit tests" OFF)

if(ROMY_MANAGER_BUILD_TESTS)
    enable_testing()
    find_package(Qt6 6.4 REQUIRED COMPONENTS Test Widgets)

    add_executable(romy-manager-tests
        tests/core_api_client_test.cpp
        src/core_api_client.cpp
        src/core_api_client.h
    )
    target_link_libraries(romy-manager-tests
        PRIVATE Qt6::Core Qt6::Network Qt6::Test
    )
    add_test(NAME romy-manager-tests COMMAND romy-manager-tests)

    add_executable(romy-manager-models-test
        tests/models_inventory_test.cpp
        src/models_jobs_page.cpp
        src/models_jobs_page.h
        src/core_api_client.cpp
        src/core_api_client.h
    )
    target_link_libraries(romy-manager-models-test
        PRIVATE Qt6::Core Qt6::Gui Qt6::Network Qt6::Widgets Qt6::Test
    )
    add_test(NAME romy-manager-models-test COMMAND romy-manager-models-test)
endif()
