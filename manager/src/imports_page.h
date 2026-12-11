#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QComboBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
class QTableWidget;
class QTimer;

class ImportsPage final : public QWidget
{
    Q_OBJECT

public:
    explicit ImportsPage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void browseSourceFile();
    void previewImport();
    void declinePreview();
    void startImportRetain();
    void removeSelectedSource();
    void verifyAllOwnership();
    void attestSelectedRuntime();

    void populateImportsTable();
    void populateRuntimesTable();
    void populateRecordsTable();
    void updateImportButtons();
    void updateRuntimeButtons();

    QJsonObject selectedImport() const;
    QJsonObject selectedRuntimeOwnership() const;

    CoreApiClient *api_ = nullptr;
    QLabel *statusLabel_ = nullptr;

    QComboBox *providerCombo_ = nullptr;
    QLineEdit *sourcePathEdit_ = nullptr;
    QLineEdit *subdirEdit_ = nullptr;
    QPushButton *previewButton_ = nullptr;
    QPushButton *declineButton_ = nullptr;
    QPushButton *importButton_ = nullptr;
    QPlainTextEdit *previewSummary_ = nullptr;
    QJsonObject currentPreview_;

    QTableWidget *importsTable_ = nullptr;
    QPushButton *removeSourceButton_ = nullptr;
    QPushButton *refreshImportsButton_ = nullptr;

    QTableWidget *runtimesTable_ = nullptr;
    QPushButton *attestRuntimeButton_ = nullptr;

    QTableWidget *recordsTable_ = nullptr;
    QPushButton *verifyOwnershipButton_ = nullptr;

    QJsonArray imports_;
    QJsonArray runtimes_;
    QJsonArray records_;
    QTimer *pollTimer_ = nullptr;
};
