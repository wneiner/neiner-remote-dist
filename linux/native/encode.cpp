#include "screen.h"
#include "wels/codec_api.h"
#include <cstdlib>
#include <cstring>
#include <vector>
extern "C" const uint8_t *nr_pixels(int *w, int *h);
static ISVCEncoder *enc; static int W, H, OW, OH; static std::vector<uint8_t> yuv, small, out; static int curKbps;

extern "C" void nr_enc_close(void) { if (enc) { enc->Uninitialize(); WelsDestroySVCEncoder(enc); enc = nullptr; } }
extern "C" int nr_enc_open(int w, int h, int outw, int outh, int fps, int kbps, int threads) {
  nr_enc_close(); if (WelsCreateSVCEncoder(&enc) || !enc) { enc = nullptr; return -1; }
  W = w; H = h; OW = outw & ~1; OH = outh & ~1;
  SEncParamExt p; enc->GetDefaultParams(&p);
  p.iUsageType = SCREEN_CONTENT_REAL_TIME; p.iPicWidth = OW; p.iPicHeight = OH; p.fMaxFrameRate = (float)fps;
  p.iRCMode = RC_BITRATE_MODE; p.iTargetBitrate = kbps * 1000; p.iMaxBitrate = UNSPECIFIED_BIT_RATE;
  p.iTemporalLayerNum = 1; p.iSpatialLayerNum = 1; p.uiIntraPeriod = 0; p.eSpsPpsIdStrategy = CONSTANT_ID; p.bEnableFrameSkip = false;
  p.iMultipleThreadIdc = (unsigned short)threads; p.iMinQp = 12; p.iMaxQp = 40; p.iComplexityMode = LOW_COMPLEXITY; p.iNumRefFrame = 1;
  p.bEnableSceneChangeDetect = false; p.bEnableBackgroundDetection = false; p.bEnableAdaptiveQuant = false; p.bEnableLongTermReference = false; p.iEntropyCodingModeFlag = 0;
  SSpatialLayerConfig &l = p.sSpatialLayers[0]; l.iVideoWidth = OW; l.iVideoHeight = OH; l.fFrameRate = (float)fps; l.iSpatialBitrate = kbps * 1000; l.iMaxSpatialBitrate = UNSPECIFIED_BIT_RATE;
  l.uiProfileIdc = PRO_BASELINE; l.uiLevelIdc = LEVEL_UNKNOWN; l.sSliceArgument.uiSliceMode = threads > 1 ? SM_FIXEDSLCNUM_SLICE : SM_SINGLE_SLICE; l.sSliceArgument.uiSliceNum = threads;
  l.bVideoSignalTypePresent = true; l.uiVideoFormat = 5; l.bFullRange = false; l.bColorDescriptionPresent = true; l.uiColorPrimaries = 1; l.uiTransferCharacteristics = 1; l.uiColorMatrix = 1;
  int quiet = WELS_LOG_QUIET; enc->SetOption(ENCODER_OPTION_TRACE_LEVEL, &quiet);
  if (enc->InitializeExt(&p)) { nr_enc_close(); return -2; }
  int f = videoFormatI420; enc->SetOption(ENCODER_OPTION_DATAFORMAT, &f);
  yuv.resize((size_t)OW * OH * 3 / 2); small.clear(); curKbps = kbps; return 0;
}
extern "C" void nr_enc_bitrate(int kbps) {
  if (!enc || kbps == curKbps) return; curKbps = kbps;
  SBitrateInfo b; b.iLayer = SPATIAL_LAYER_ALL; b.iBitrate = kbps * 1000; enc->SetOption(ENCODER_OPTION_BITRATE, &b);
}
// Area average with weights in 1/256: text stays legible when the picture gets smaller.
static const uint8_t *scaled(const uint8_t *s) {
  if (W == OW && H == OH) return s;
  if (OW >= W - 1 && OH >= H - 1) { // only an odd line less
    small.resize((size_t)OW * OH * 4); for (int y = 0; y < OH; y++) memcpy(&small[(size_t)y * OW * 4], s + (size_t)y * W * 4, (size_t)OW * 4); return small.data();
  }
  small.resize((size_t)OW * OH * 4); static std::vector<uint32_t> acc; static std::vector<uint32_t> hl; acc.assign((size_t)OW * 3, 0); hl.resize((size_t)OW * 3);
  auto line = [&](int y) { const uint8_t *p = s + (size_t)y * W * 4;
    for (int x = 0; x < OW; x++) { uint32_t a = (uint64_t)x * W * 256 / OW, b = (uint64_t)(x + 1) * W * 256 / OW, r[3] = {0, 0, 0};
      for (uint32_t q = a; q < b;) { uint32_t i = q >> 8, e = (i + 1) << 8, n = (e < b ? e : b) - q; r[0] += p[i * 4] * n; r[1] += p[i * 4 + 1] * n; r[2] += p[i * 4 + 2] * n; q += n; }
      uint32_t d = b - a; hl[x * 3] = r[0] / d; hl[x * 3 + 1] = r[1] / d; hl[x * 3 + 2] = r[2] / d; } };
  int have = -1;
  for (int y = 0; y < OH; y++) { uint32_t a = (uint64_t)y * H * 256 / OH, b = (uint64_t)(y + 1) * H * 256 / OH; std::fill(acc.begin(), acc.end(), 0);
    for (uint32_t q = a; q < b;) { uint32_t i = q >> 8, e = (i + 1) << 8, n = (e < b ? e : b) - q; if ((int)i != have) { line(i); have = i; } for (int k = 0; k < OW * 3; k++) acc[k] += hl[k] * n; q += n; }
    uint8_t *o = &small[(size_t)y * OW * 4]; uint32_t d = b - a; for (int x = 0; x < OW; x++) { o[x * 4] = acc[x * 3] / d; o[x * 4 + 1] = acc[x * 3 + 1] / d; o[x * 4 + 2] = acc[x * 3 + 2] / d; } }
  return small.data();
}
static void to_yuv(const uint8_t *s) { // BT.709, limited range
  uint8_t *Y = yuv.data(), *U = Y + (size_t)OW * OH, *V = U + (size_t)OW * OH / 4; const int sw = OW * 4;
  for (int y = 0; y < OH; y++) { const uint8_t *__restrict p = s + (size_t)y * sw; uint8_t *__restrict o = Y + (size_t)y * OW; for (int x = 0; x < OW; x++) o[x] = (uint8_t)((p[x * 4] * 16 + p[x * 4 + 1] * 157 + p[x * 4 + 2] * 47 + 4224) >> 8); }
  for (int y = 0; y < OH / 2; y++) { const uint8_t *__restrict a = s + (size_t)y * 2 * sw, *__restrict b = a + sw; uint8_t *__restrict u = U + (size_t)y * (OW / 2), *__restrict v = V + (size_t)y * (OW / 2);
    for (int x = 0; x < OW / 2; x++) { int B = a[x * 8] + a[x * 8 + 4] + b[x * 8] + b[x * 8 + 4], G = a[x * 8 + 1] + a[x * 8 + 5] + b[x * 8 + 1] + b[x * 8 + 5], R = a[x * 8 + 2] + a[x * 8 + 6] + b[x * 8 + 2] + b[x * 8 + 6];
      u[x] = (uint8_t)((112 * B - 87 * G - 26 * R + 131584) >> 10); v[x] = (uint8_t)((112 * R - 102 * G - 10 * B + 131584) >> 10); } }
}
extern "C" int nr_enc_frame(int key, uint8_t **data, int *isKey) {
  if (!enc) return -1; int w, h; const uint8_t *s = nr_pixels(&w, &h); if (w != W || h != H) return -2;
  to_yuv(scaled(s)); if (key) enc->ForceIntraFrame(true);
  SSourcePicture pic; memset(&pic, 0, sizeof pic); pic.iPicWidth = OW; pic.iPicHeight = OH; pic.iColorFormat = videoFormatI420; pic.iStride[0] = OW; pic.iStride[1] = pic.iStride[2] = OW / 2;
  pic.pData[0] = yuv.data(); pic.pData[1] = pic.pData[0] + (size_t)OW * OH; pic.pData[2] = pic.pData[1] + (size_t)OW * OH / 4; static long long t; pic.uiTimeStamp = (t += 16);
  SFrameBSInfo info; memset(&info, 0, sizeof info); if (enc->EncodeFrame(&pic, &info) != cmResultSuccess) return -3;
  *isKey = info.eFrameType == videoFrameTypeIDR; if (info.eFrameType == videoFrameTypeSkip) return 0;
  out.clear(); for (int i = 0; i < info.iLayerNum; i++) { const SLayerBSInfo &l = info.sLayerInfo[i]; int n = 0; for (int k = 0; k < l.iNalCount; k++) n += l.pNalLengthInByte[k]; out.insert(out.end(), l.pBsBuf, l.pBsBuf + n); }
  *data = out.data(); return (int)out.size();
}
