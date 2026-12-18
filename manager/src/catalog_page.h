#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

#include <QStringList>

class QComboBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;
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
    void populateTargetPipes();
    void populateFunctionOptions();
    void updateActionButtons();
    void assignSelectedModelToFunction();
    void clearSelectedModelFunction();
    void installSelectedItem();
    void cancelSelectedDownload();
    void requestCoachReview();
    void showCoachReviewDialog(const QJsonObject &review);
    void searchOllamaLibrary();
    void uninstallSelectedModel();
    void refreshInstalledInventory();
    void rebuildInstalledInventory();
    void dispatchNextReviewUninstall();

    struct PendingReviewUninstall
    {
        QString name;
        QString provider;
        QString installRef;
    };

    QJsonObject selectedCatalogEntry() const;

    CoreApiClient *api_ = nullptr;
    QLabel *hardwareBanner_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QComboBox *categoryCombo_ = nullptr;
    QLineEdit *filterEdit_ = nullptr;
    QLabel *targetPipeLabel_ = nullptr;
    QComboBox *targetPipeCombo_ = nullptr;
    QComboBox *functionCombo_ = nullptr;
    QPushButton *assignModelButton_ = nullptr;
    QPushButton *clearFunctionButton_ = nullptr;
    QTableWidget *catalogTable_ = nullptr;
    QPushButton *installCatalogButton_ = nullptr;
    QPushButton *cancelDownloadButton_ = nullptr;
    QPushButton *uninstallCatalogButton_ = nullptr;
    QPushButton *coachReviewButton_ = nullptr;


    QJsonObject hardwareProfile_;
    QJsonArray catalogItems_;
    QJsonArray visibleItems_;
    QJsonArray livePipes_;
    QJsonArray libraryResults_;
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
    bool reopenReviewAfterUninstall_ = false;
    QList<PendingReviewUninstall> reviewUninstallQueue_;
    QStringList reviewUninstallErrors_;
    int reviewUninstallDone_ = 0;
    int reviewUninstallTotal_ = 0;
};
