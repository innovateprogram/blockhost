use std::sync::{Arc, Mutex, RwLock};
use std::time::Duration;

use futures_util::{SinkExt, StreamExt};
use reqwest::Method;
use rustls::client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier};
use rustls::crypto::CryptoProvider;
use rustls::pki_types::{CertificateDer, ServerName, UnixTime};
use rustls::{DigitallySignedStruct, SignatureScheme};
use serde::Serialize;
use serde::de::DeserializeOwned;
use serde_json::Value;
use sha2::{Digest, Sha256};
use tokio_tungstenite::tungstenite::Message;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;

use crate::model::*;

#[derive(Debug, Clone)]
pub struct ApiError {
    pub status: Option<u16>,
    pub msg: String,
}

impl std::fmt::Display for ApiError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.msg)
    }
}

impl ApiError {
    pub fn net(e: impl std::fmt::Display) -> Self {
        ApiError { status: None, msg: e.to_string() }
    }
    pub fn offline(&self) -> bool {
        self.status.is_none()
    }
}

pub type Res<T> = Result<T, ApiError>;

pub fn fingerprint(der: &[u8]) -> String {
    let sum = Sha256::digest(der);
    sum.iter().map(|b| format!("{b:02X}")).collect::<Vec<_>>().join(":")
}

#[derive(Debug)]
struct PinVerifier {
    pin: Option<String>,
    seen: Arc<Mutex<Option<String>>>,
    provider: Arc<CryptoProvider>,
}

impl ServerCertVerifier for PinVerifier {
    fn verify_server_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        _intermediates: &[CertificateDer<'_>],
        _server_name: &ServerName<'_>,
        _ocsp: &[u8],
        _now: UnixTime,
    ) -> Result<ServerCertVerified, rustls::Error> {
        let fp = fingerprint(end_entity.as_ref());
        *self.seen.lock().unwrap() = Some(fp.clone());
        match &self.pin {
            Some(p) if p.eq_ignore_ascii_case(&fp) => Ok(ServerCertVerified::assertion()),
            Some(_) => Err(rustls::Error::General("the server certificate changed".into())),
            None => Ok(ServerCertVerified::assertion()),
        }
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls12_signature(message, cert, dss, &self.provider.signature_verification_algorithms)
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls13_signature(message, cert, dss, &self.provider.signature_verification_algorithms)
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.provider.signature_verification_algorithms.supported_schemes()
    }
}

fn tls_config(pin: Option<String>, seen: Arc<Mutex<Option<String>>>) -> Arc<rustls::ClientConfig> {
    #[allow(deprecated)]
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let verifier = Arc::new(PinVerifier { pin, seen, provider: provider.clone() });
    let cfg = rustls::ClientConfig::builder_with_provider(provider)
        .with_safe_default_protocol_versions()
        .unwrap()
        .dangerous()
        .with_custom_certificate_verifier(verifier)
        .with_no_client_auth();
    Arc::new(cfg)
}

#[derive(Clone)]
struct Link {
    base: String,
    http: reqwest::Client,
}

impl Link {
    fn new(base: String, http: reqwest::Client) -> Arc<RwLock<Link>> {
        Arc::new(RwLock::new(Link { base, http }))
    }
}

#[derive(Clone)]
pub struct Client {
    link: Arc<RwLock<Link>>,
    tls: Option<Arc<rustls::ClientConfig>>,
    pub token: Option<String>,
    pub seen: Arc<Mutex<Option<String>>>,
}

pub fn enc(s: &str) -> String {
    urlencoding::encode(s).into_owned()
}

impl Client {
    pub fn local(base: &str) -> Self {
        let http = reqwest::Client::builder()
            .http1_only()
            .connect_timeout(Duration::from_secs(5))
            .no_proxy()
            .build()
            .unwrap();
        Client { link: Link::new(base.trim_end_matches('/').to_string(), http), tls: None, token: None, seen: Arc::default() }
    }

    pub fn remote(address: &str, pin: Option<String>) -> Self {
        let seen: Arc<Mutex<Option<String>>> = Arc::default();
        let tls = tls_config(pin, seen.clone());
        let http = reqwest::Client::builder()
            .http1_only()
            .connect_timeout(Duration::from_secs(6))
            .use_preconfigured_tls((*tls).clone())
            .build()
            .unwrap();
        Client { link: Link::new(format!("https://{address}"), http), tls: Some(tls), token: None, seen }
    }

    pub fn redirect(&self, address: &str) {
        let Some(tls) = &self.tls else { return };
        let http = reqwest::Client::builder()
            .http1_only()
            .connect_timeout(Duration::from_secs(6))
            .use_preconfigured_tls((**tls).clone())
            .build()
            .unwrap();
        *self.link.write().unwrap() = Link { base: format!("https://{address}"), http };
    }

    fn link(&self) -> Link {
        self.link.read().unwrap().clone()
    }

    pub fn with_token(mut self, token: Option<String>) -> Self {
        self.token = token;
        self
    }

    pub fn seen_fingerprint(&self) -> Option<String> {
        self.seen.lock().unwrap().clone()
    }

    fn builder(&self, method: Method, path: &str) -> reqwest::RequestBuilder {
        let link = self.link();
        let mut b = link.http.request(method, format!("{}{}", link.base, path));
        if let Some(t) = &self.token {
            b = b.bearer_auth(t);
        }
        b.header("User-Agent", "BlockHost app")
    }

    async fn finish(res: Result<reqwest::Response, reqwest::Error>) -> Res<bytes_ext::Body> {
        let res = res.map_err(|e| ApiError::net(describe(&e)))?;
        let status = res.status();
        let body = res.bytes().await.map_err(|e| ApiError::net(describe(&e)))?;
        if !status.is_success() {
            let msg = serde_json::from_slice::<Value>(&body)
                .ok()
                .and_then(|v| v.get("error").and_then(|e| e.as_str()).map(String::from))
                .unwrap_or_else(|| status.canonical_reason().unwrap_or("request failed").to_string());
            return Err(ApiError { status: Some(status.as_u16()), msg });
        }
        Ok(bytes_ext::Body(body.to_vec()))
    }

    pub async fn call<T: DeserializeOwned>(&self, method: Method, path: &str, body: Option<Value>) -> Res<T> {
        let mut b = self.builder(method, path).timeout(Duration::from_secs(120));
        if let Some(v) = body {
            b = b.json(&v);
        }
        let body = Self::finish(b.send().await).await?;
        let data = if body.0.is_empty() { b"null".to_vec() } else { body.0 };
        serde_json::from_slice(&data).map_err(|e| ApiError { status: Some(200), msg: format!("unexpected reply: {e}") })
    }

    pub async fn get<T: DeserializeOwned>(&self, path: &str) -> Res<T> {
        self.call(Method::GET, path, None).await
    }

    pub async fn post<T: DeserializeOwned, B: Serialize>(&self, path: &str, body: &B) -> Res<T> {
        self.call(Method::POST, path, Some(serde_json::to_value(body).unwrap())).await
    }

    pub async fn put<T: DeserializeOwned, B: Serialize>(&self, path: &str, body: &B) -> Res<T> {
        self.call(Method::PUT, path, Some(serde_json::to_value(body).unwrap())).await
    }

    pub async fn patch<T: DeserializeOwned, B: Serialize>(&self, path: &str, body: &B) -> Res<T> {
        self.call(Method::PATCH, path, Some(serde_json::to_value(body).unwrap())).await
    }

    pub async fn delete(&self, path: &str) -> Res<Value> {
        self.call(Method::DELETE, path, None).await
    }

    pub async fn post_empty<T: DeserializeOwned>(&self, path: &str) -> Res<T> {
        self.call(Method::POST, path, None).await
    }

    pub async fn upload_chunk(&self, path: &str, offset: u64, total: u64, data: Vec<u8>) -> Res<Value> {
        let url = format!("{path}&offset={offset}&total={total}");
        let res = self.builder(Method::PUT, &url).timeout(Duration::from_secs(600)).body(data).send().await;
        let res = res.map_err(|e| ApiError::net(describe(&e)))?;
        let status = res.status();
        let body = res.bytes().await.map_err(|e| ApiError::net(describe(&e)))?;
        let v: Value = serde_json::from_slice(&body).unwrap_or(Value::Null);
        if status.as_u16() == 409 {
            if let Some(exp) = v.get("expected").and_then(|e| e.as_u64()) {
                return Ok(serde_json::json!({ "received": exp }));
            }
        }
        if !status.is_success() {
            let msg = v.get("error").and_then(|e| e.as_str()).unwrap_or("upload failed").to_string();
            return Err(ApiError { status: Some(status.as_u16()), msg });
        }
        Ok(v)
    }

    pub async fn download(&self, path: &str, dest: &std::path::Path, mut progress: impl FnMut(u64)) -> Res<u64> {
        use tokio::io::AsyncWriteExt;
        let res = self.builder(Method::GET, path).send().await.map_err(|e| ApiError::net(describe(&e)))?;
        if !res.status().is_success() {
            return Err(ApiError { status: Some(res.status().as_u16()), msg: format!("download failed ({})", res.status()) });
        }
        let mut file = tokio::fs::File::create(dest).await.map_err(ApiError::net)?;
        let mut stream = res.bytes_stream();
        let mut n = 0u64;
        while let Some(chunk) = stream.next().await {
            let chunk = chunk.map_err(|e| ApiError::net(describe(&e)))?;
            file.write_all(&chunk).await.map_err(ApiError::net)?;
            n += chunk.len() as u64;
            progress(n);
        }
        file.flush().await.map_err(ApiError::net)?;
        Ok(n)
    }

    pub async fn websocket(&self, path: &str) -> Res<Ws> {
        let base = self.link().base;
        let url = if base.starts_with("https://") {
            format!("wss://{}{}", &base[8..], path)
        } else {
            format!("ws://{}{}", base.trim_start_matches("http://"), path)
        };
        let mut req = url.into_client_request().map_err(ApiError::net)?;
        if let Some(t) = &self.token {
            req.headers_mut().insert("Authorization", format!("Bearer {t}").parse().unwrap());
        }
        let connector = self.tls.as_ref().map(|c| tokio_tungstenite::Connector::Rustls(c.clone()));
        let fut = tokio_tungstenite::connect_async_tls_with_config(req, None, false, connector);
        let (ws, _) = tokio::time::timeout(Duration::from_secs(10), fut)
            .await
            .map_err(|_| ApiError::net("connection timed out"))?
            .map_err(|e| match e {
                tokio_tungstenite::tungstenite::Error::Http(r) => {
                    ApiError { status: Some(r.status().as_u16()), msg: format!("refused ({})", r.status()) }
                }
                e => ApiError::net(e),
            })?;
        Ok(Ws(ws))
    }

    pub async fn auth_state(&self) -> Res<AuthState> {
        self.get("/api/auth/state").await
    }

    pub async fn discover(&self) -> Res<Discover> {
        self.get("/api/discover").await
    }
}

pub struct Ws(tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>>);

pub enum WsMsg {
    Text(String),
    Binary(Vec<u8>),
}

impl Ws {
    pub fn split(self) -> (WsSender, WsReceiver) {
        let (tx, rx) = self.0.split();
        (WsSender(tx), WsReceiver(rx))
    }
}

pub struct WsSender(
    futures_util::stream::SplitSink<
        tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>>,
        Message,
    >,
);

pub struct WsReceiver(
    futures_util::stream::SplitStream<tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>>>,
);

impl WsSender {
    pub async fn text(&mut self, s: String) -> bool {
        self.0.send(Message::Text(s.into())).await.is_ok()
    }
    pub async fn binary(&mut self, b: Vec<u8>) -> bool {
        self.0.send(Message::Binary(b.into())).await.is_ok()
    }
}

impl WsReceiver {
    pub async fn next(&mut self) -> Option<WsMsg> {
        loop {
            match self.0.next().await? {
                Ok(Message::Text(t)) => return Some(WsMsg::Text(t.to_string())),
                Ok(Message::Binary(b)) => return Some(WsMsg::Binary(b.to_vec())),
                Ok(Message::Close(_)) => return None,
                Ok(_) => continue,
                Err(_) => return None,
            }
        }
    }
}

fn describe(e: &reqwest::Error) -> String {
    use std::error::Error;
    let mut msg = String::new();
    let mut src: Option<&dyn Error> = e.source();
    while let Some(s) = src {
        msg = s.to_string();
        src = s.source();
    }
    if msg.contains("certificate changed") {
        return "the server certificate changed".into();
    }
    if e.is_timeout() {
        return "the server did not answer in time".into();
    }
    if e.is_connect() {
        if msg.is_empty() {
            return "could not connect".into();
        }
        return format!("could not connect: {msg}");
    }
    if msg.is_empty() { e.to_string() } else { msg }
}

pub mod bytes_ext {
    pub struct Body(pub Vec<u8>);
}
