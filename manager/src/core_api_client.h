#pragma once

#include <QJsonObject>
#include <QNetworkAccessManager>
#include <QObject>
#include <QUrl>

class CoreApiClient final : public QObject
{
    Q_OBJECT

public:
    explicit CoreApiClient(QObject *parent = nullptr);

    void setBaseUrl(const QUrl &url);
    QUrl baseUrl() const;

    void getJson(const QString &endpoint);
    void postJson(const QString &endpoint, const QJsonObject &body);
    void putJson(const QString &endpoint, const QJsonObject &body);
    void deleteJson(const QString &endpoint);

    static QUrl endpointUrl(const QUrl &baseUrl, const QString &endpoint);

signals:
    void requestSucceeded(const QString &endpoint, const QJsonObject &response);
    void requestFailed(const QString &endpoint, const QString &message);

private:
    void sendJsonRequest(const QByteArray &method, const QString &endpoint,
                         const QJsonObject &body = {});

    QNetworkAccessManager network_;
    QUrl baseUrl_;
};