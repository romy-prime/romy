#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

#include <QStringList>

class QComboBox;
class QDialog;
class QLabel;
class QLineEdit;
class QPushButton;
class QFrame;
class QGroupBox;
class QHBoxLayout;
class QProgressBar;
class QSplitter;
class QTableWidget;
class QVBoxLayout;
class QWidget;
class QTimer;

class CatalogPage final : public QWidget
{
    Q_OBJECT

public:
    explicit CatalogPage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();
    void setExpertMode(bool enabled);

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populateCatalog();
    void populateComputePipes();
    void updateDetailPanel();
    void assignModelToCapability(const QString &capabilityId);
    void clearModelAssignment(const QString &capabilityId);
    void openLocalImportDialog();
    void previewLocalImport();
    void confirmLocalImport();
    void installSelectedItem(const QString &backendId = QString());
    void cancelSelectedDownload();
    void searchOllamaLibrary();
    void uninstallSelectedModel();
    void refreshInstalledInventory();
    void rebuildInstalledInventory();

    QJsonObject selectedCatalogEntry() const;

    CoreApiClient *api_ = nullptr;
    QLabel *hardwareBanner_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QComboBox *categoryCombo_ = nullptr;
    QLineEdit *filterEdit_ = nullptr;
    QComboBox *collectionCombo_ = nullptr;
    QTableWidget *catalogTable_ = nullptr;
    QLabel *installedMetric_ = nullptr;
    QLabel *availableMetric_ = nullptr;
    QLabel *activeMetric_ = nullptr;
    QLabel *pipesMetric_ = nullptr;
    QLabel *detailTitle_ = nullptr;
    QLabel *detailState_ = nullptr;
    QLabel *detailDescription_ = nullptr;
    QLabel *detailPlacement_ = nullptr;
    QLabel *detailMetadata_ = nullptr;
    QLabel *activitySummary_ = nullptr;
    QProgressBar *installProgress_ = nullptr;
    QComboBox *computePipeCombo_ = nullptr;
    QComboBox *assignmentCombo_ = nullptr;
    QPushButton *primaryActionButton_ = nullptr;
    QPushButton *uninstallButton_ = nullptr;
    QPushButton *assignButton_ = nullptr;
    QPushButton *clearAssignmentButton_ = nullptr;
    QPushButton *importLocalButton_ = nullptr;
    QWidget *computeStrip_ = nullptr;
    QHBoxLayout *computeStripLayout_ = nullptr;
    bool expertMode_ = false;
    QDialog *localImportDialog_ = nullptr;
    QComboBox *localImportProvider_ = nullptr;
    QLineEdit *localImportPath_ = nullptr;
    QLineEdit *localImportSubdir_ = nullptr;
    QLabel *localImportPreviewLabel_ = nullptr;
    QPushButton *confirmLocalImportButton_ = nullptr;
    QJsonObject localImportPreview_;


    QJsonObject hardwareProfile_;
    QJsonArray catalogItems_;
    QJsonArray visibleItems_;
    QJsonArray livePipes_;
    QJsonArray libraryResults_;
    QJsonArray importRecords_;
    QJsonArray installedRows_;
    QJsonArray pipelineEvaluations_;
    QJsonArray pipelinePairings_;
    QJsonArray functionCapabilities_;
    QJsonObject assignments_;
    QJsonArray modelInventoryBackends_;
    QJsonArray backends_;
    QJsonArray providers_;
    QTimer *installPollTimer_ = nullptr;
    QString pendingHighlightId_;
    QString pendingDeleteBackendId_;
    QString pendingDeleteModelId_;
};
