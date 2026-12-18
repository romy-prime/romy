#pragma once

#include <QJsonObject>
#include <QStringList>
#include <QNetworkAccessManager>
#include <QObject>
#include <QUrl>
#include <QUrlQuery>

class CoreApiClient final : public QObject
{
    Q_OBJECT

public:
    explicit CoreApiClient(QObject *parent = nullptr);

    void setBaseUrl(const QUrl &url);
    QUrl baseUrl() const;

    void getJson(const QString &endpoint);
    void getJson(const QString &endpoint, const QUrlQuery &query);
    void postJson(const QString &endpoint, const QJsonObject &body);
    void putJson(const QString &endpoint, const QJsonObject &body);
    void patchJson(const QString &endpoint, const QJsonObject &body);
    void deleteJson(const QString &endpoint);
    void uploadKnowledgeFiles(const QStringList &paths, const QString &collection,
                              const QString &storagePolicy, bool visionPass);

    static QUrl endpointUrl(const QUrl &baseUrl, const QString &endpoint);
    static QUrl endpointUrl(const QUrl &baseUrl, const QString &endpoint,
                            const QUrlQuery &query);

signals:
    void requestSucceeded(const QString &endpoint, const QJsonObject &response);
    void requestFailed(const QString &endpoint, const QString &message);

private:
    void sendJsonRequest(const QByteArray &method, const QString &endpoint,
                         const QJsonObject &body = {},
                         const QUrlQuery &query = {});

    QNetworkAccessManager network_;
    QUrl baseUrl_;
};