#pragma once

#include "core_api_client.h"

#include <QDateTime>
#include <QElapsedTimer>
#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

#include <QStringList>

class QCheckBox;
class QComboBox;
class QDialog;
class QGroupBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;
class QProgressBar;
class QStackedWidget;
class QTabBar;
class QPlainTextEdit;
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
    void updateDetailPanel();
    void removeImportedSource();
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
    void refreshArenaCandidates();
    void refreshArenaReviewStatus();
    void startArenaRun();
    void runNextArenaPrompt();
    void finishArenaRun();
    void handleArenaResponse(const QString &endpoint, const QJsonObject &response);
    void handleArenaFailure(const QString &endpoint, const QString &message);
    void exportArenaReport();
    void importArenaScorecard();
    void applyArenaRecommendations();

    QJsonObject selectedCatalogEntry() const;

    CoreApiClient *api_ = nullptr;
    QLabel *hardwareBanner_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QLabel *modelStoreSummaryLabel_ = nullptr;
    QLabel *detailTitle_ = nullptr;
    QLabel *detailState_ = nullptr;
    QLabel *detailDescription_ = nullptr;
    QLabel *detailPlacements_ = nullptr;
    QLabel *detailAssignments_ = nullptr;
    QProgressBar *detailProgress_ = nullptr;
    QComboBox *categoryCombo_ = nullptr;
    QLineEdit *filterEdit_ = nullptr;
    QWidget *catalogFilterToolbar_ = nullptr;
    QTableWidget *catalogTable_ = nullptr;
    QTabBar *catalogTabs_ = nullptr;
    QStackedWidget *catalogViewStack_ = nullptr;
    QWidget *arenaPage_ = nullptr;
    QGroupBox *detailGroup_ = nullptr;
    QCheckBox *hideIncompatibleCheck_ = nullptr;
    QTableWidget *arenaCandidatesTable_ = nullptr;
    QComboBox *arenaRoleCombo_ = nullptr;
    QPushButton *arenaRunButton_ = nullptr;
    QPushButton *arenaExportButton_ = nullptr;
    QPushButton *arenaImportScorecardButton_ = nullptr;
    QPushButton *arenaApplyButton_ = nullptr;
    QLabel *arenaStatusLabel_ = nullptr;
    QProgressBar *arenaProgress_ = nullptr;
    QPlainTextEdit *arenaResultsView_ = nullptr;
    QComboBox *targetCombo_ = nullptr;
    QComboBox *assignmentCombo_ = nullptr;
    QPushButton *installButton_ = nullptr;
    QPushButton *cancelButton_ = nullptr;
    QPushButton *uninstallButton_ = nullptr;
    QPushButton *assignButton_ = nullptr;
    QPushButton *unassignButton_ = nullptr;
    QPushButton *removeOriginalButton_ = nullptr;
    QPushButton *importLocalButton_ = nullptr;
    QDialog *localImportDialog_ = nullptr;
    QComboBox *localImportProvider_ = nullptr;
    QLineEdit *localImportPath_ = nullptr;
    QLineEdit *localImportSubdir_ = nullptr;
    QLabel *localImportPreviewLabel_ = nullptr;
    QPushButton *confirmLocalImportButton_ = nullptr;
    QJsonObject localImportPreview_;

    QJsonObject hardwareProfile_;
    QJsonObject modelStorageSettings_;
    QJsonArray catalogItems_;
    QJsonArray modelCatalogueEntries_;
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

    QJsonObject arenaSnapshot_;
    QJsonArray arenaPrompts_;
    QJsonArray arenaQueue_;
    QJsonArray arenaRunResults_;
    QElapsedTimer arenaRequestTimer_;
    QString arenaPendingEndpoint_;
    int arenaCandidateIndex_ = 0;
    int arenaPromptIndex_ = 0;
    int arenaFinishedCalls_ = 0;
    int arenaTotalCalls_ = 0;
    QString arenaRunId_;
    QString arenaRole_;
    QDateTime arenaRunStartedAt_;
    QJsonObject arenaLatestScorecard_;
    QJsonObject arenaPendingExport_;
    QString arenaPendingExportPath_;
    bool arenaRunActive_ = false;
    bool arenaSnapshotPending_ = false;
};
