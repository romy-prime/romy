#include "core_api_client.h"

#include <QJsonDocument>
#include <QJsonParseError>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QTimer>

CoreApiClient::CoreApiClient(QObject *parent)
    : QObject(parent),
      baseUrl_(QStringLiteral("http://127.0.0.1:8092/api/v1"))
{
}

void CoreApiClient::setBaseUrl(const QUrl &url)
{
    baseUrl_ = url;
}

QUrl CoreApiClient::baseUrl() const
{
    return baseUrl_;
}

QUrl CoreApiClient::endpointUrl(const QUrl &baseUrl, const QString &endpoint)
{
    return endpointUrl(baseUrl, endpoint, QUrlQuery{});
}

QUrl CoreApiClient::endpointUrl(const QUrl &baseUrl, const QString &endpoint,
                                const QUrlQuery &query)
{
    QUrl result = baseUrl;

    QString basePath = result.path();
    while (basePath.endsWith(QLatin1Char('/'))) {
        basePath.chop(1);
    }

    QString endpointPath = endpoint;
    while (endpointPath.startsWith(QLatin1Char('/'))) {
        endpointPath.remove(0, 1);
    }

    if (!basePath.endsWith(QLatin1Char('/'))) {
        basePath.append(QLatin1Char('/'));
    }

    result.setPath(basePath + endpointPath);
    result.setQuery(query);
    result.setFragment(QString());
    return result;
}

void CoreApiClient::getJson(const QString &endpoint)
{
    sendJsonRequest(QByteArrayLiteral("GET"), endpoint);
}

void CoreApiClient::getJson(const QString &endpoint, const QUrlQuery &query)
{
    sendJsonRequest(QByteArrayLiteral("GET"), endpoint, {}, query);
}

void CoreApiClient::postJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("POST"), endpoint, body);
}

void CoreApiClient::putJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("PUT"), endpoint, body);
}

void CoreApiClient::patchJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("PATCH"), endpoint, body);
}

void CoreApiClient::deleteJson(const QString &endpoint)
{
    sendJsonRequest(QByteArrayLiteral("DELETE"), endpoint);
}

void CoreApiClient::sendJsonRequest(const QByteArray &method, const QString &endpoint,
                                    const QJsonObject &body, const QUrlQuery &query)
{
    const QString scheme = baseUrl_.scheme().toLower();
    if (!baseUrl_.isValid()
        || baseUrl_.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        emit requestFailed(endpoint,
                           tr("The Core API URL must be a valid HTTP or HTTPS URL."));
        return;
    }

    QNetworkRequest request(endpointUrl(baseUrl_, endpoint, query));
    request.setHeader(QNetworkRequest::UserAgentHeader, QStringLiteral("RomyManager"));
    request.setRawHeader(QByteArrayLiteral("Accept"), QByteArrayLiteral("application/json"));

    const QByteArray payload = body.isEmpty()
        ? QByteArray()
        : QJsonDocument(body).toJson(QJsonDocument::Compact);

    QNetworkReply *reply = nullptr;
    if (method == QByteArrayLiteral("GET")) {
        reply = network_.get(request);
    } else if (method == QByteArrayLiteral("POST")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.post(request, payload);
    } else if (method == QByteArrayLiteral("PUT")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.put(request, payload);
    } else if (method == QByteArrayLiteral("PATCH")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.sendCustomRequest(request, QByteArrayLiteral("PATCH"), payload);
    } else if (method == QByteArrayLiteral("DELETE")) {
        reply = network_.deleteResource(request);
    } else {
        emit requestFailed(endpoint, tr("Unsupported Core API request method."));
        return;
    }

    auto *timeout = new QTimer(reply);
    timeout->setSingleShot(true);
    connect(timeout, &QTimer::timeout, reply, [reply]() {
        reply->setProperty("romyRequestTimedOut", true);
        reply->abort();
    });
    int timeoutMs = 10000;
    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        // Core verifies runtime residency, coordinates the shared-store lock,
        // deletes through the provider, and verifies every configured consumer.
        timeoutMs = 240000;
    } else if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        // Core verifies the model is absent from every consumer before creating
        // the asynchronous pull job.
        timeoutMs = 35000;
    } else if (endpoint.endsWith(QStringLiteral("/probe"))
               || endpoint.endsWith(QStringLiteral("/models"))) {
        timeoutMs = 20000;
    } else if (endpoint == QStringLiteral("models/catalog")) {
        timeoutMs = 45000;
    } else if (endpoint == QStringLiteral("models")) {
        timeoutMs = 60000;
    } else if (endpoint == QStringLiteral("catalog/ollama/search")) {
        timeoutMs = 20000;
    } else if (endpoint == QStringLiteral("advisor/review")
               || endpoint == QStringLiteral("memory/consolidate")) {
        timeoutMs = 30000;
    } else if (endpoint == QStringLiteral("advisor/catalog/uninstall")
               || endpoint == QStringLiteral("knowledge/ingest/folder")) {
        timeoutMs = 60000;
    } else if (endpoint == QStringLiteral("router/plan")) {
        timeoutMs = 105000;
    } else if (endpoint.endsWith(QStringLiteral("/start"))) {
        // Core waits for the managed provider endpoint to pass its readiness check.
        timeoutMs = 30000;
    } else if (endpoint.endsWith(QStringLiteral("/stop"))) {
        // Core may wait for graceful process-group shutdown before forcing termination.
        timeoutMs = 15000;
    }
    timeout->start(timeoutMs);

    connect(reply, &QNetworkReply::finished, this, [this, reply, timeout, endpoint]() {
        timeout->stop();
        const QByteArray payload = reply->readAll();

        if (reply->property("romyRequestTimedOut").toBool()) {
            emit requestFailed(endpoint, tr("The request timed out."));
            reply->deleteLater();
            return;
        }

        QJsonParseError parseError;
        const QJsonDocument document = QJsonDocument::fromJson(payload, &parseError);

        if (reply->error() != QNetworkReply::NoError) {
            QString detail = reply->errorString();
            if (document.isObject()) {
                const QString serverError = document.object()
                                                .value(QStringLiteral("error"))
                                                .toString();
                if (!serverError.isEmpty()) {
                    detail = serverError;
                }
            }

            const int statusCode = reply->attribute(
                QNetworkRequest::HttpStatusCodeAttribute).toInt();
            if (statusCode > 0) {
                emit requestFailed(
                    endpoint, tr("Core returned HTTP %1: %2").arg(statusCode).arg(detail));
            } else {
                emit requestFailed(endpoint, detail);
            }

            reply->deleteLater();
            return;
        }

        if (parseError.error != QJsonParseError::NoError || !document.isObject()) {
            emit requestFailed(endpoint, tr("Core returned an invalid JSON response."));
            reply->deleteLater();
            return;
        }

        const QJsonObject response = document.object();
        if (!response.value(QStringLiteral("ok")).toBool()) {
            const QString detail = response.value(QStringLiteral("error")).toString(
                tr("Core reported that the request was not successful."));
            emit requestFailed(endpoint, detail);
            reply->deleteLater();
            return;
        }

        emit requestSucceeded(endpoint, response);
        reply->deleteLater();
    });
}