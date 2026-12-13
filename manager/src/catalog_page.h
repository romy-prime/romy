#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QComboBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QSplitter;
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
    void updateActionButtons();
    void updateLibraryButtons();
    void installSelectedItem();
    void cancelSelectedDownload();
    void requestCoachReview();
    void showCoachReviewDialog(const QJsonObject &review);
    void searchOllamaLibrary();
    void installLibrarySelection();

    QJsonObject selectedCatalogEntry() const;
    QJsonObject selectedLibraryEntry() const;

    CoreApiClient *api_ = nullptr;
    QLabel *hardwareBanner_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QComboBox *categoryCombo_ = nullptr;
    QLineEdit *filterEdit_ = nullptr;
    QLabel *targetPipeLabel_ = nullptr;
    QComboBox *targetPipeCombo_ = nullptr;
    QTableWidget *catalogTable_ = nullptr;
    QSplitter *splitter_ = nullptr;
    QPushButton *installCatalogButton_ = nullptr;
    QPushButton *cancelDownloadButton_ = nullptr;
    QPushButton *coachReviewButton_ = nullptr;

    QLineEdit *librarySearchEdit_ = nullptr;
    QTableWidget *libraryTable_ = nullptr;
    QPushButton *installLibraryButton_ = nullptr;

    QJsonObject hardwareProfile_;
    QJsonArray catalogItems_;
    QJsonArray visibleItems_;
    QJsonArray livePipes_;
    QJsonArray libraryResults_;
    QTimer *installPollTimer_ = nullptr;
    QString pendingHighlightId_;
    bool reopenReviewAfterUninstall_ = false;
};
