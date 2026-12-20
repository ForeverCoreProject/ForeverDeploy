// CloudFront viewer-request function (edge.tf): names the website's visitor in x-forever-viewer, replacing whatever
// the visitor sent there. The website counts sign-ups by it (CLIENT_IP_HEADER) only on requests that also carry the
// x-forever-origin secret, which CloudFront adds on the way to the origin.
function handler(event) {
  event.request.headers['x-forever-viewer'] = { value: event.viewer.ip };
  return event.request;
}
