#include "main_window.h"

#include <QApplication>
#include <QCoreApplication>
#include <QIcon>

int main(int argc, char *argv[])
{
    QApplication app(argc, argv);

    QCoreApplication::setOrganizationName(QStringLiteral("Romy Prime"));
    QCoreApplication::setApplicationName(QStringLiteral("Romy Manager"));
    QCoreApplication::setApplicationVersion(QString::fromLatin1(ROMY_MANAGER_VERSION));
    app.setApplicationDisplayName(QStringLiteral("Romy Manager"));
    app.setDesktopFileName(QStringLiteral("romy-manager"));
    app.setWindowIcon(QIcon::fromTheme(
        QStringLiteral("romy-manager"),
        QIcon(QStringLiteral(":/icons/romy-manager.svg"))));

    MainWindow window;
    window.show();

    return app.exec();
}
