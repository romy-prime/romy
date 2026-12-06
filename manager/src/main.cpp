#include "main_window.h"

#include <QApplication>
#include <QCoreApplication>

int main(int argc, char *argv[])
{
    QApplication app(argc, argv);

    QCoreApplication::setOrganizationName(QStringLiteral("Romy Prime"));
    QCoreApplication::setApplicationName(QStringLiteral("Romy Manager"));
    QCoreApplication::setApplicationVersion(QString::fromLatin1(ROMY_MANAGER_VERSION));
    app.setApplicationDisplayName(QStringLiteral("Romy Manager"));

    MainWindow window;
    window.show();

    return app.exec();
}
