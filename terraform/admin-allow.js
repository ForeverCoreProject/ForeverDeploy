// CloudFront viewer-request function (edge.tf): the admin page answers only the listed IPv4 networks.
var CIDRS = ${cidrs};

function toInt(ip) {
  var p = ip.split('.');
  if (p.length !== 4) return -1;
  return (((+p[0]) << 24) >>> 0) + ((+p[1]) << 16) + ((+p[2]) << 8) + (+p[3]);
}

function handler(event) {
  var ip = toInt(event.viewer.ip);
  for (var i = 0; i < CIDRS.length; i++) {
    var bits = CIDRS[i][1];
    var mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
    if (ip >= 0 && ((ip & mask) >>> 0) === ((toInt(CIDRS[i][0]) & mask) >>> 0)) return event.request;
  }
  return { statusCode: 403, statusDescription: 'Forbidden' };
}
