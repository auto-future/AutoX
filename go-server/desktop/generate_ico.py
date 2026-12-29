'''根据 appicon.png 生成 Windows 多尺寸 icon.ico（wails 桌面端 exe 图标）。

用法：
    python generate_ico.py

产物：
    build/windows/icon.ico （16/32/48/64/128/256 多尺寸）

说明：
    wails build 会读取 build/windows/icon.ico 作为 exe 图标。
    build/ 目录被 .gitignore 忽略，CI 上 checkout 后没有该文件，
    因此必须在构建流程中动态生成，否则 exe 会退回默认白色图标。
'''

from PIL import Image
import os

DESKTOP_DIR = os.path.dirname(os.path.abspath(__file__))
APPICON_PATH = os.path.join(DESKTOP_DIR, 'appicon.png')
WINDOWS_DIR = os.path.join(DESKTOP_DIR, 'build', 'windows')
ICO_PATH = os.path.join(WINDOWS_DIR, 'icon.ico')

SIZES = [(16, 16), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]


def main():
    if not os.path.exists(APPICON_PATH):
        raise SystemExit(f'appicon.png not found: {APPICON_PATH}')

    img = Image.open(APPICON_PATH).convert('RGBA')
    os.makedirs(WINDOWS_DIR, exist_ok=True)

    img.save(ICO_PATH, format='ICO', sizes=SIZES)

    print(f'ICO generated: {ICO_PATH}')
    print(f'  source: {APPICON_PATH} ({img.size[0]}x{img.size[1]})')
    print(f'  sizes: {SIZES}')
    print(f'  size: {os.path.getsize(ICO_PATH)} bytes')


if __name__ == '__main__':
    main()
