#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <mmdeviceapi.h>
#include <audioclient.h>
#include <ksmedia.h>
#include <cstdio>
#include <cstdint>
#include <cstring>
#include <io.h>
#include <fcntl.h>

static void fail(const char* message, HRESULT hr) {
    std::fprintf(stderr, "%s (HRESULT 0x%08lx)\n", message, (unsigned long)hr);
}
#define RELEASE(p) do { if (p) { (p)->Release(); (p) = nullptr; } } while (0)

int main() {
    _setmode(_fileno(stdout), _O_BINARY);
    HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    if (FAILED(hr)) { fail("COM initialization failed", hr); return 1; }

    IMMDeviceEnumerator* enumerator = nullptr;
    IMMDevice* device = nullptr;
    IAudioClient* client = nullptr;
    IAudioCaptureClient* capture = nullptr;
    WAVEFORMATEXTENSIBLE format{};

    hr = CoCreateInstance(__uuidof(MMDeviceEnumerator), nullptr, CLSCTX_ALL,
                         __uuidof(IMMDeviceEnumerator), (void**)&enumerator);
    if (FAILED(hr)) { fail("Audio device enumerator failed", hr); goto cleanup; }
    hr = enumerator->GetDefaultAudioEndpoint(eRender, eConsole, &device);
    if (FAILED(hr)) { fail("Default playback device not found", hr); goto cleanup; }
    hr = device->Activate(__uuidof(IAudioClient), CLSCTX_ALL, nullptr, (void**)&client);
    if (FAILED(hr)) { fail("WASAPI client activation failed", hr); goto cleanup; }

    format.Format.wFormatTag = WAVE_FORMAT_EXTENSIBLE;
    format.Format.nChannels = 2;
    format.Format.nSamplesPerSec = 48000;
    format.Format.wBitsPerSample = 32;
    format.Format.nBlockAlign = 8;
    format.Format.nAvgBytesPerSec = 48000 * 8;
    format.Format.cbSize = sizeof(WAVEFORMATEXTENSIBLE) - sizeof(WAVEFORMATEX);
    format.Samples.wValidBitsPerSample = 32;
    format.dwChannelMask = SPEAKER_FRONT_LEFT | SPEAKER_FRONT_RIGHT;
    format.SubFormat = KSDATAFORMAT_SUBTYPE_IEEE_FLOAT;

    hr = client->IsFormatSupported(AUDCLNT_SHAREMODE_SHARED, &format.Format, nullptr);
    if (hr != S_OK) {
        fail("Playback device does not support 48 kHz stereo float capture", hr);
        goto cleanup;
    }
    hr = client->Initialize(AUDCLNT_SHAREMODE_SHARED,
        AUDCLNT_STREAMFLAGS_LOOPBACK, 1000000, 0, &format.Format, nullptr);
    if (FAILED(hr)) { fail("WASAPI loopback initialization failed", hr); goto cleanup; }
    hr = client->GetService(__uuidof(IAudioCaptureClient), (void**)&capture);
    if (FAILED(hr)) { fail("WASAPI capture service unavailable", hr); goto cleanup; }
    hr = client->Start();
    if (FAILED(hr)) { fail("WASAPI capture start failed", hr); goto cleanup; }

    std::fprintf(stderr, "WASAPI loopback active: 48 kHz stereo float\n");
    for (;;) {
        UINT32 packetFrames = 0;
        hr = capture->GetNextPacketSize(&packetFrames);
        if (FAILED(hr)) { fail("WASAPI packet query failed", hr); break; }
        if (packetFrames == 0) { Sleep(4); continue; }

        while (packetFrames > 0) {
            BYTE* data = nullptr;
            UINT32 frames = 0;
            DWORD flags = 0;
            hr = capture->GetBuffer(&data, &frames, &flags, nullptr, nullptr);
            if (FAILED(hr)) { fail("WASAPI buffer read failed", hr); goto cleanup; }
            const size_t bytes = (size_t)frames * 2 * sizeof(float);
            if (flags & AUDCLNT_BUFFERFLAGS_SILENT) {
                static const float silence[2048] = {};
                size_t remaining = bytes;
                while (remaining) {
                    size_t chunk = remaining < sizeof(silence) ? remaining : sizeof(silence);
                    if (std::fwrite(silence, 1, chunk, stdout) != chunk) {
                        capture->ReleaseBuffer(frames); goto cleanup;
                    }
                    remaining -= chunk;
                }
            } else if (data && std::fwrite(data, 1, bytes, stdout) != bytes) {
                capture->ReleaseBuffer(frames); goto cleanup;
            }
            capture->ReleaseBuffer(frames);
            if (std::fflush(stdout) != 0) goto cleanup;
            hr = capture->GetNextPacketSize(&packetFrames);
            if (FAILED(hr)) { fail("WASAPI packet query failed", hr); goto cleanup; }
        }
    }

cleanup:
    if (client) client->Stop();
    RELEASE(capture);
    RELEASE(client);
    RELEASE(device);
    RELEASE(enumerator);
    CoUninitialize();
    return 1;
}
