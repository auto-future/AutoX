"""
根据 AutoX logo 设计生成应用图标
设计：紫色(#6366f1)圆角矩形背景 + 白色粗体X + 淡紫色(#a5b4fc)半透明圆点
"""
from PIL import Image, ImageDraw, ImageFont
import os

def create_rounded_rect(size, radius, color):
    """创建圆角矩形蒙版"""
    mask = Image.new('L', (size, size), 0)
    draw = ImageDraw.Draw(mask)
    draw.rounded_rectangle([(0, 0), (size-1, size-1)], radius=radius, fill=255)
    return mask

def generate_icon(size):
    """生成指定尺寸的图标"""
    # 比例因子（基于128x128设计）
    scale = size / 128.0
    radius = int(24 * scale)
    
    # 创建图像
    img = Image.new('RGBA', (size, size), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)
    
    # 绘制紫色圆角矩形背景
    draw.rounded_rectangle(
        [(0, 0), (size-1, size-1)],
        radius=radius,
        fill=(99, 102, 241, 255)  # #6366f1
    )
    
    # 绘制淡紫色半透明圆点（在X上方）
    circle_cx = int(64 * scale)
    circle_cy = int(38 * scale)
    circle_r = int(12 * scale)
    draw.ellipse(
        [
            circle_cx - circle_r,
            circle_cy - circle_r,
            circle_cx + circle_r,
            circle_cy + circle_r
        ],
        fill=(165, 180, 252, 153)  # #a5b4fc with 0.6 opacity (255*0.6=153)
    )
    
    # 绘制白色X字母
    font_size = int(64 * scale)
    x_center = int(64 * scale)
    y_baseline = int(84 * scale)
    
    # 尝试使用系统字体
    font = None
    font_candidates = [
        'C:/Windows/Fonts/arialbd.ttf',  # Arial Bold
        'C:/Windows/Fonts/arial.ttf',     # Arial
        'C:/Windows/Fonts/segoeuib.ttf',  # Segoe UI Bold
        'C:/Windows/Fonts/segoeui.ttf',   # Segoe UI
    ]
    for fp in font_candidates:
        if os.path.exists(fp):
            try:
                font = ImageFont.truetype(fp, font_size)
                break
            except:
                pass
    
    if font is None:
        font = ImageFont.load_default()
    
    # 计算文字位置
    bbox = draw.textbbox((0, 0), 'X', font=font)
    text_width = bbox[2] - bbox[0]
    text_height = bbox[3] - bbox[1]
    text_x = x_center - text_width // 2
    text_y = y_baseline - text_height  # 基线对齐
    
    draw.text((text_x, text_y), 'X', fill=(255, 255, 255, 255), font=font)
    
    return img


# 生成appicon.png (1024x1024, Wails 源图标)
output_dir = os.path.dirname(os.path.abspath(__file__))
appicon_path = os.path.join(output_dir, 'appicon.png')

icon_1024 = generate_icon(1024)
icon_1024.save(appicon_path, 'PNG')
print(f"✅ appicon.png 生成完成: {appicon_path}")
print(f"   尺寸: 1024x1024")
print(f"   大小: {os.path.getsize(appicon_path)} bytes")

# 同时生成256x256备用
icon_256_path = os.path.join(output_dir, 'icon_256.png')
icon_256 = generate_icon(256)
icon_256.save(icon_256_path, 'PNG')
print(f"✅ icon_256.png 生成完成: {icon_256_path}")
